package billing

import (
	"errors"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"github.com/jackc/pgx/v5/pgconn"
	"sync"
	"testing"
)

func TestLegacyInstallmentPersistenceAgainstPostgreSQL(t *testing.T) {
	db := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	pool := db.OpenPool(t)
	ctx := t.Context()
	write := func(g LegacyInstallmentGraph) error {
		return pool.WithinTransaction(ctx, func(tx database.Transaction) error {
			if err := LockLegacyInstallments(ctx, tx); err != nil {
				return err
			}
			return ImportLegacyInstallments(ctx, tx, g)
		})
	}
	inspect := func(g LegacyInstallmentGraph, want bool) {
		t.Helper()
		err := pool.WithinTransaction(ctx, func(tx database.Transaction) error {
			if err := LockLegacyInstallments(ctx, tx); err != nil {
				return err
			}
			p, m, err := InspectLegacyInstallments(ctx, tx, g)
			if err == nil && (!p || m != want) {
				t.Fatal("graph/proof mismatch", p, m, want)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	count := func() int {
		t.Helper()
		var n int
		if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM billing.payments)+(SELECT count(*) FROM billing.installment_plans)+(SELECT count(*) FROM billing.installments)+(SELECT count(*) FROM billing.legacy_installment_receipts)+(SELECT count(*) FROM billing.transactions)+(SELECT count(*) FROM billing.allocations)+(SELECT count(*) FROM billing.receipts)`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, amounts := range [][]int64{nil, {50}, {100}, {100, 100}} {
		g := legacyInstallmentFixture(t, amounts)
		if err := write(g); err != nil {
			t.Fatal(err)
		}
		inspect(g, true)
		if err := write(g); err == nil {
			t.Fatal("live graph adopted")
		}
	}
	before := count()
	g := legacyInstallmentFixture(t, []int64{100})
	// Active plans still require real live causation or an exact historical proof.
	err := pool.WithinTransaction(ctx, func(tx database.Transaction) error {
		if err := LockLegacyInstallments(ctx, tx); err != nil {
			return err
		}
		if err := ImportLegacyPayment(ctx, tx, g.Payment); err != nil {
			return err
		}
		return insertInstallmentPlan(ctx, tx, g.Plan, g.Installments)
	})
	var pgerr *pgconn.PgError
	if !errors.As(err, &pgerr) || pgerr.ConstraintName != "installment_activation_causation_check" || count() != before {
		t.Fatal("missing activation causation accepted", err)
	}
	abort := errors.New("caller journal failed")
	err = pool.WithinTransaction(ctx, func(tx database.Transaction) error {
		if err := LockLegacyInstallments(ctx, tx); err != nil {
			return err
		}
		if err := ImportLegacyInstallments(ctx, tx, g); err != nil {
			return err
		}
		return abort
	})
	if !errors.Is(err, abort) || count() != before {
		t.Fatal("caller rollback", err)
	}
	// Last-row provenance failure rolls back payment, collections and schedule.
	_, err = pool.Exec(ctx, `CREATE FUNCTION billing.fail_test_installment_receipt() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'late failure' USING ERRCODE='23514'; END $$; CREATE TRIGGER fail_test_installment_receipt BEFORE INSERT ON billing.legacy_installment_receipts FOR EACH ROW EXECUTE FUNCTION billing.fail_test_installment_receipt()`)
	if err != nil {
		t.Fatal(err)
	}
	if err := write(g); !errors.Is(err, ErrLegacyPaymentConflict) || count() != before {
		t.Fatal("partial late write", err)
	}
	_, err = pool.Exec(ctx, `DROP TRIGGER fail_test_installment_receipt ON billing.legacy_installment_receipts; DROP FUNCTION billing.fail_test_installment_receipt()`)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make(chan error, 4)
	for range 4 {
		wg.Add(1)
		go func() { defer wg.Done(); results <- write(g) }()
	}
	wg.Wait()
	close(results)
	wins := 0
	for err := range results {
		if err == nil {
			wins++
		} else if !errors.Is(err, ErrLegacyPaymentConflict) {
			t.Fatal(err)
		}
	}
	if wins != 1 {
		t.Fatal("race winners", wins)
	}
	inspect(g, true)
	for _, sql := range []string{`UPDATE billing.legacy_installment_receipts SET initial_digest=initial_digest`, `DELETE FROM billing.legacy_installment_receipts`, `UPDATE billing.installment_plans SET activation_event_id=gen_random_uuid() WHERE status='active'`, `UPDATE billing.installment_plans SET activated_at=activated_at+interval '1 second',updated_at=updated_at+interval '1 second' WHERE status='active'`} {
		if _, err := pool.Exec(ctx, sql); err == nil {
			t.Fatal("historical causation mutated", sql)
		}
	}
	// Ordinary later collection progression must remain possible and inspect does
	// not reset it. No activation event is fabricated for historical activation.
	_, err = pool.Exec(ctx, `UPDATE billing.installment_plans SET status='paid',completed_at=updated_at+interval '1 minute',updated_at=updated_at+interval '1 minute' WHERE id=$1::uuid`, g.Plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	inspect(g, false)
	var fake, events int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM billing.installment_plans WHERE activation_event_id IS NOT NULL),(SELECT count(*) FROM shared.outbox_events)`).Scan(&fake, &events); err != nil || fake != 0 || events != 0 {
		t.Fatal("fabricated event", fake, events, err)
	}
	engine, err := migration.New(db.URL(), migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = engine.Close() })
	before = count()
	state, err := engine.Run(ctx, migration.Command{Direction: migration.DirectionVersion})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := engine.Run(ctx, migration.Command{Direction: migration.DirectionDown, Steps: int(state.Version) - 41}); err == nil || count() != before {
		t.Fatal("destructive downgrade", err)
	}
}
