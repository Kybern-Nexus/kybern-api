package billing

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"github.com/google/uuid"
)

func TestLegacyPaymentPersistenceAgainstPostgreSQL(t *testing.T) {
	db := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	pool := db.OpenPool(t)
	ctx := t.Context()
	write := func(g LegacyPaymentGraph) error {
		return pool.WithinTransaction(ctx, func(tx database.Transaction) error {
			if err := LockLegacyPayments(ctx, tx); err != nil {
				return err
			}
			return ImportLegacyPayment(ctx, tx, g)
		})
	}
	inspect := func(g LegacyPaymentGraph) (bool, bool) {
		t.Helper()
		var present, matches bool
		err := pool.WithinTransaction(ctx, func(tx database.Transaction) error {
			if err := LockLegacyPayments(ctx, tx); err != nil {
				return err
			}
			var e error
			present, matches, e = InspectLegacyPaymentGraph(ctx, tx, g)
			return e
		})
		if err != nil {
			t.Fatal(err)
		}
		return present, matches
	}
	counts := func() []int {
		t.Helper()
		var p, tr, a, r, o int
		if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM billing.payments),(SELECT count(*) FROM billing.transactions),(SELECT count(*) FROM billing.allocations),(SELECT count(*) FROM billing.receipts),(SELECT count(*) FROM shared.outbox_events)`).Scan(&p, &tr, &a, &r, &o); err != nil {
			t.Fatal(err)
		}
		return []int{p, tr, a, r, o}
	}
	for _, amounts := range [][]int64{nil, {100}, {100, 100}} {
		g := legacyPaymentGraphFixture(t, amounts)
		if p, m := inspect(g); p || m {
			t.Fatal("empty target adopted")
		}
		if err := write(g); err != nil {
			t.Fatal(err)
		}
		if p, m := inspect(g); !p || !m {
			t.Fatal("persisted graph mismatch")
		}
		wrong := g
		wrong.Payment.PayerUserID = UserID(uuid.NewString())
		if p, m := inspect(wrong); !p || m {
			t.Fatal("different payer adopted as matching content")
		}
		// Exact content is not authority to adopt a record: insertion still fails.
		if err := write(g); err == nil {
			t.Fatal("existing rows silently adopted")
		}
	}
	before := counts()
	if before[0] != 3 || before[1] != 3 || before[2] != 3 || before[3] != 3 || before[4] != 0 {
		t.Fatalf("counts %v", before)
	}
	// A collision late in graph insertion must roll back prior rows too.
	var number string
	if err := pool.QueryRow(ctx, `SELECT number FROM billing.receipts LIMIT 1`).Scan(&number); err != nil {
		t.Fatal(err)
	}
	g := legacyPaymentGraphFixture(t, []int64{100, 100})
	g.Collections[1].Receipt.Number = number
	if err := write(g); !errors.Is(err, ErrLegacyPaymentConflict) || strings.Contains(err.Error(), number) {
		t.Fatal("receipt collision classification/privacy failed", err)
	}
	if after := counts(); !sameLegacyCounts(before, after) {
		t.Fatalf("partial write after collision %v", after)
	}
	// Cross-domain linkage/mapping/journal failures can abort the SAME transaction.
	g = legacyPaymentGraphFixture(t, []int64{100})
	abort := errors.New("caller provenance stage failed")
	err := pool.WithinTransaction(ctx, func(tx database.Transaction) error {
		if err := LockLegacyPayments(ctx, tx); err != nil {
			return err
		}
		if err := ImportLegacyPayment(ctx, tx, g); err != nil {
			return err
		}
		return abort
	})
	if !errors.Is(err, abort) || !sameLegacyCounts(before, counts()) {
		t.Fatal("caller rollback failed", err)
	}
	// Racing attempts never duplicate or overwrite a graph.
	g = legacyPaymentGraphFixture(t, []int64{100, 100})
	var wg sync.WaitGroup
	results := make(chan error, 4)
	for range 4 {
		wg.Add(1)
		go func() { defer wg.Done(); results <- write(g) }()
	}
	wg.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		}
	}
	if success != 1 {
		t.Fatalf("successful racing inserts %d", success)
	}
	if p, m := inspect(g); !p || !m {
		t.Fatal("concurrent result mismatch")
	}
	// Database immutability still protects imported collections.
	if _, err := pool.Exec(ctx, `UPDATE billing.receipts SET number='CHANGED-001' WHERE id=$1::uuid`, g.Collections[0].Receipt.ID); err == nil {
		t.Fatal("receipt mutation allowed")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM billing.allocations WHERE id=$1::uuid`, g.Collections[0].Allocation.ID); err == nil {
		t.Fatal("allocation deletion allowed")
	}
	// An unexpected live attempt invalidates exact graph comparison.
	at := g.Payment.UpdatedAt.Add(time.Minute)
	if _, err := pool.Exec(ctx, `INSERT INTO billing.transactions(id,payment_id,provider,provider_reference,amount_minor,currency,status_changed_at,created_at,updated_at) VALUES($1,$2,'paystack','UNEXPECTED-LIVE-ATTEMPT',1,'NGN',$3,$3,$3)`, uuid.NewString(), g.Payment.ID, at); err != nil {
		t.Fatal(err)
	}
	if p, m := inspect(g); !p || m {
		t.Fatal("additional target transaction ignored")
	}
	if c := counts(); c[4] != 0 {
		t.Fatal("historical import emitted live events")
	}
}

func sameLegacyCounts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
