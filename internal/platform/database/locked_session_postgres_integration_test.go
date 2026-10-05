package database_test

import (
	"errors"
	"testing"
	"time"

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
	// pg_terminate_backend signals termination; socket closure can be observed
	// before PostgreSQL has finished releasing session locks. Check eventual
	// cleanup within a bounded deadline, not scheduler-dependent immediacy.
	assertReleased := func(label string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			got, err := other.WithAdvisoryLock(ctx, 730003, 1, func(*database.LockedSession) error { return nil })
			if err != nil {
				t.Fatalf("%s cleanup check: %v", label, err)
			}
			if got {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s leaked lock after cleanup deadline", label)
			}
			select {
			case <-ctx.Done():
				t.Fatalf("%s cleanup cancelled: %v", label, ctx.Err())
			case <-time.After(10 * time.Millisecond):
			}
		}
	}
	assertReleased("dead backend")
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
	assertReleased("panic")
}
