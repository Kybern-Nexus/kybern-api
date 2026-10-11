// Creates the first administrator only in the dedicated V2 staging database.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/workforce"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

func main() {
	confirm := flag.Bool("confirm-staging", false, "Confirm creation in the dedicated staging database")
	relationship := flag.String("relationship", "", "employee or contractor")
	flag.Parse()
	if err := run(*confirm, *relationship); err != nil {
		// Do not expose DSNs, passwords or personal data through provider errors.
		fmt.Fprintln(os.Stderr, "Staging bootstrap failed; verify environment, explicit confirmation, relationship and fresh database prerequisites.")
		os.Exit(1)
	}
	fmt.Println("Initial staging administrator and active Workforce relationship created. Password replacement is required at sign-in.")
}

func run(confirm bool, relationship string) error {
	dsn := os.Getenv("DATABASE_URL")
	u, err := url.Parse(dsn)
	if err != nil || !confirm || os.Getenv("APP_ENV") != "staging" || u.Hostname() != "postgres" || u.Path != "/kybern_v2_staging" {
		return fmt.Errorf("dedicated staging database and explicit confirmation required")
	}
	email, err := identity.NormalizeEmail(os.Getenv("KYBERN_BOOTSTRAP_ADMIN_EMAIL"))
	if err != nil {
		return err
	}
	password := os.Getenv("KYBERN_BOOTSTRAP_ADMIN_PASSWORD")
	if password == "" {
		return fmt.Errorf("password required")
	}
	now := time.Now().UTC()
	userID := uuid.NewString()
	candidate, err := workforce.NewMember(workforce.MemberID(uuid.NewString()), workforce.UserID(userID), workforce.RelationshipKind(relationship), now)
	if err != nil {
		return err
	}
	hash, err := identity.NewPasswordHasher().Hash([]byte(password))
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	db, err := database.Open(ctx, dsn)
	if err != nil {
		return err
	}
	defer db.Close()
	acquired, err := db.WithAdvisoryLock(ctx, 4242, 43, func(session *database.LockedSession) error {
		return session.WithinTransaction(ctx, func(tx database.Transaction) error {
			var existingAdmin bool
			err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM auth.role_assignments a JOIN auth.roles r ON r.id=a.role_id WHERE r.role_key='platform.admin' AND a.revoked_at IS NULL)`).Scan(&existingAdmin)
			if err != nil {
				return err
			}
			if existingAdmin {
				return fmt.Errorf("initial administrator already exists; use invitation workflow")
			}
			var existing string
			err = tx.QueryRow(ctx, `SELECT id::text FROM auth.users WHERE normalized_email=$1`, strings.ToLower(email)).Scan(&existing)
			if err == nil {
				return fmt.Errorf("account already exists; bootstrap must not modify it")
			}
			if !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
			_, err = tx.Exec(ctx, `INSERT INTO auth.users(id,email,normalized_email,status,status_changed_at,email_verified_at,created_at,updated_at) VALUES($1,$2,$3,'active',$4,$4,$4,$4)`, userID, email, strings.ToLower(email), now)
			if err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `INSERT INTO auth.credentials(user_id,kind,password_algorithm,password_hash,status,must_change_at_next_login,created_at,updated_at) VALUES($1,'password','argon2id',$2,'active',true,$3,$3)`, userID, hash.Encoded(), now)
			if err != nil {
				return err
			}
			var roleID string
			if err = tx.QueryRow(ctx, `SELECT id::text FROM auth.roles WHERE role_key='platform.admin'`).Scan(&roleID); err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, `INSERT INTO auth.role_assignments(user_id,role_id,granted_at) VALUES($1,$2,$3)`, userID, roleID, now); err != nil {
				return err
			}
			store := workforce.NewPostgreSQLStore(bootstrapTransaction{tx})
			created, err := store.CreateMember(ctx, candidate, candidate.UserID)
			if err != nil {
				return err
			}
			if created.Replayed {
				return fmt.Errorf("unexpected staff replay")
			}
			_, err = store.TransitionMember(ctx, created.Member.ID, created.Member.Version, workforce.MemberStatusActive, now, candidate.UserID)
			return err
		})
	})
	if err != nil {
		return err
	}
	if !acquired {
		return fmt.Errorf("another staging bootstrap is running")
	}
	return nil
}

type bootstrapTransaction struct{ database.Transaction }

func (tx bootstrapTransaction) WithinTransaction(ctx context.Context, fn func(database.Transaction) error) error {
	return fn(tx.Transaction)
}
