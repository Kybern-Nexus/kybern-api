// Repairs a local development admin bootstrap that omitted its staff record.
// It never assigns an Identity role or reactivates an existing staff record.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/url"
	"os"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/workforce"
)

func main() {
	userID := flag.String("user-id", "", "Existing platform administrator UUID")
	relationship := flag.String("relationship", "", "Explicit employee or contractor relationship")
	flag.Parse()
	if err := run(*userID, *relationship); err != nil {
		log.Fatal(err)
	}
}

func run(userID, relationship string) error {
	dsn := os.Getenv("DATABASE_URL")
	u, err := url.Parse(dsn)
	if err != nil || (u.Hostname() != "localhost" && u.Hostname() != "127.0.0.1" && u.Hostname() != "::1") || os.Getenv("APP_ENV") != "development" {
		return fmt.Errorf("requires APP_ENV=development and a loopback DATABASE_URL")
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
			var eligible bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (
			SELECT 1 FROM auth.users u
			JOIN auth.role_assignments ra ON ra.user_id=u.id
			JOIN auth.roles r ON r.id=ra.role_id
			WHERE u.id=$1::uuid AND u.status='active'
			AND r.role_key='platform.admin' AND ra.revoked_at IS NULL
			AND ra.granted_at<=now() AND (ra.expires_at IS NULL OR ra.expires_at>now())
		)`, userID).Scan(&eligible); err != nil {
				return err
			}
			if !eligible {
				return fmt.Errorf("target must already be an active platform administrator")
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
			_, err = store.TransitionMember(ctx, created.Member.ID, created.Member.Version, workforce.MemberStatusActive, time.Now().UTC(), candidate.UserID)
			return err
		})
	})
	if err == nil && !acquired {
		return fmt.Errorf("another Workforce bootstrap is running")
	}
	if err == nil {
		fmt.Println("Local administrator Workforce bootstrap completed.")
	}
	return err
}

// Keep creation, activation, and their domain events in one transaction.
type bootstrapTransaction struct{ database.Transaction }

func (tx bootstrapTransaction) WithinTransaction(ctx context.Context, fn func(database.Transaction) error) error {
	return fn(tx.Transaction)
}
