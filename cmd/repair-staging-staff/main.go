// Repairs an explicitly selected staging staff account missing its staff record.
// It never assigns an Identity role or reactivates an existing staff record.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/workforce"
)

func main() {
	email := flag.String("email", "", "Existing platform staff account email")
	confirm := flag.Bool("confirm-staging", false, "Confirm a staging-only staff repair")
	relationship := flag.String("relationship", "", "Explicit employee or contractor relationship")
	flag.Parse()
	if err := run(*email, *relationship, *confirm); err != nil {
		log.Fatal(err)
	}
}

func run(email, relationship string, confirm bool) error {
	dsn := os.Getenv("DATABASE_URL")
	if !confirm || os.Getenv("APP_ENV") != "staging" || dsn == "" || strings.TrimSpace(email) == "" || (relationship != "employee" && relationship != "contractor") {
		return fmt.Errorf("requires staging environment, explicit confirmation, email and employee/contractor relationship")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	db, err := database.Open(ctx, dsn)
	if err != nil {
		return err
	}
	defer db.Close()
	acquired, err := db.WithAdvisoryLock(ctx, 4242, 42, func(session *database.LockedSession) error {
		return session.WithinTransaction(ctx, func(tx database.Transaction) error {
			var databaseName string
			if err := tx.QueryRow(ctx, `SELECT current_database()`).Scan(&databaseName); err != nil || databaseName != "kybern_v2_staging" {
				return fmt.Errorf("requires the dedicated staging database")
			}
			var userID string
			if err := tx.QueryRow(ctx, `SELECT id::text FROM auth.users WHERE normalized_email=$1`, strings.ToLower(strings.TrimSpace(email))).Scan(&userID); err != nil {
				return fmt.Errorf("selected identity not found")
			}

			var accountStatus string
			if err := tx.QueryRow(ctx, `SELECT status FROM auth.users WHERE id=$1::uuid`, userID).Scan(&accountStatus); err != nil {
				return err
			}
			var eligible bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (
			SELECT 1 FROM auth.users u
			JOIN auth.role_assignments ra ON ra.user_id=u.id
			JOIN auth.roles r ON r.id=ra.role_id
			WHERE u.id=$1::uuid AND u.status IN ('active','pending')
			AND r.role_key IN ('platform.admin','academy.instructor') AND ra.revoked_at IS NULL
			AND ra.granted_at<=now() AND (ra.expires_at IS NULL OR ra.expires_at>now())
		)`, userID).Scan(&eligible); err != nil {
				return err
			}
			if !eligible && accountStatus == "pending" {
				if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM auth.invitations i JOIN auth.one_time_secrets ots ON ots.id=i.one_time_secret_id JOIN auth.roles r ON r.id=i.role_id WHERE ots.user_id=$1::uuid AND ots.status='active' AND ots.expires_at>now() AND r.role_key IN ('platform.admin','academy.instructor'))`, userID).Scan(&eligible); err != nil {
					return err
				}
			}
			if !eligible {
				return fmt.Errorf("target must already be an active platform staff account")
			}
			var exists bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM workforce.members WHERE identity_user_id=$1::uuid)`, userID).Scan(&exists); err != nil {
				return err
			}
			if exists {
				return fmt.Errorf("staff history already exists; use the normal Workforce lifecycle")
			}
			var memberID string
			if err := tx.QueryRow(ctx, `SELECT gen_random_uuid()::text`).Scan(&memberID); err != nil {
				return err
			}
			candidate, err := workforce.NewMember(workforce.MemberID(memberID), workforce.UserID(userID), workforce.RelationshipKind(relationship), time.Now().UTC())
			if err != nil {
				return err
			}
			store := workforce.NewPostgreSQLStore(bootstrapTransaction{tx})
			created, err := store.CreateMember(ctx, candidate, candidate.UserID)
			if err != nil {
				return err
			}
			if created.Replayed {
				return fmt.Errorf("staff record created concurrently; review its lifecycle")
			}
			if accountStatus == "pending" {
				return nil
			}
			_, err = store.TransitionMember(ctx, created.Member.ID, created.Member.Version, workforce.MemberStatusActive, time.Now().UTC(), candidate.UserID)
			return err
		})
	})
	if err == nil && !acquired {
		return fmt.Errorf("another Workforce bootstrap is running")
	}
	if err == nil {
		fmt.Println("Staging staff account employee/contractor record reconciled with the account status.")
	}
	return err
}

// Keep creation, activation, and their domain events in one transaction.
type bootstrapTransaction struct{ database.Transaction }

func (tx bootstrapTransaction) WithinTransaction(ctx context.Context, fn func(database.Transaction) error) error {
	return fn(tx.Transaction)
}
