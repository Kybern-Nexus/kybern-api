package database_test

import (
	"errors"
	"testing"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
)

func TestLockedSessionAgainstPostgreSQL(t *testing.T) {
	ctx := t.Context()
	fixture := integration.NewPostgreSQL(t)
	pool, other := fixture.OpenPool(t), fixture.OpenPool(t)
	stop := errors.New("operator cancelled")
	acquired, err := pool.WithAdvisoryLock(ctx, 730003, 1, func(session *database.LockedSession) error {
		var pid int
		if err := session.WithinTransaction(ctx, func(tx database.Transaction) error { return tx.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&pid) }); err != nil {
			t.Fatal(err)
		}
		got, err := other.WithAdvisoryLock(ctx, 730003, 1, func(*database.LockedSession) error { t.Fatal("competing lock acquired"); return nil })
		if err != nil || got {
			t.Fatalf("competing session=%t %v", got, err)
		}
		var terminated bool
		if err := other.QueryRow(ctx, `SELECT pg_terminate_backend($1)`, pid).Scan(&terminated); err != nil || !terminated {
			t.Fatalf("terminate=%t %v", terminated, err)
		}
		// Losing the lock's backend also loses the only write connection. The
		// callback must not silently acquire a fresh unprotected pooled session.
		if err := session.WithinTransaction(ctx, func(tx database.Transaction) error { _, err := tx.Exec(ctx, `SELECT 1`); return err }); err == nil {
			t.Fatal("writes survived loss of lock backend")
		}
		return stop
	})
	if !acquired || !errors.Is(err, stop) {
		t.Fatalf("terminated callback=%t %v", acquired, err)
	}
	acquired, err = other.WithAdvisoryLock(ctx, 730003, 1, func(*database.LockedSession) error { return nil })
	if !acquired || err != nil {
		t.Fatalf("dead backend leaked lock: %t %v", acquired, err)
	}
	// Panic cleanup must also discard the physical connection, not return a
	// session-scoped lock to an otherwise reusable connection pool.
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("expected panic")
			}
		}()
		_, _ = pool.WithAdvisoryLock(ctx, 730003, 1, func(*database.LockedSession) error { panic("test") })
	}()
	acquired, err = other.WithAdvisoryLock(ctx, 730003, 1, func(*database.LockedSession) error { return nil })
	if !acquired || err != nil {
		t.Fatalf("panic leaked lock: %t %v", acquired, err)
	}
}
