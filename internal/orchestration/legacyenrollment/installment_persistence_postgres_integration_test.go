package legacyenrollment

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/installmentbilling"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"github.com/google/uuid"
)

func TestLegacyInstallmentEnrollmentPersistenceAgainstPostgreSQL(t *testing.T) {
	db := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	pool := db.OpenPool(t)
	ctx := t.Context()
	cat := catalogueFixture(t)
	require(t, pool.WithinTransaction(ctx, func(tx database.Transaction) error { return academy.ImportLegacyCatalogue(ctx, tx, cat) }))
	newCandidate := func(amount int64, overdue bool) (identity.LegacyPrincipal, academy.LegacyInstallmentEnrollmentGraph, billing.LegacyInstallmentGraph) {
		a, b := installmentRelationshipForCatalogue(t, cat, amount, overdue)
		u, err := identity.NewUser(identity.UserID(a.Enrollment.Application.ApplicantUserID), uuid.NewString()+"@example.com", a.Enrollment.Application.CreatedAt)
		require(t, err)
		return identity.LegacyPrincipal{User: u}, a, b
	}
	importIdentity := func(p identity.LegacyPrincipal) {
		require(t, pool.WithinTransaction(ctx, func(tx database.Transaction) error { _, err := identity.ImportLegacyPrincipal(ctx, tx, p); return err }))
	}
	write := func(p identity.LegacyPrincipal, a academy.LegacyInstallmentEnrollmentGraph, b billing.LegacyInstallmentGraph) error {
		return pool.WithinTransaction(ctx, func(tx database.Transaction) error {
			return InsertInstallmentEnrollment(ctx, tx, p, a, b, time.Now().UTC().Truncate(time.Microsecond))
		})
	}
	inspect := func(a academy.LegacyInstallmentEnrollmentGraph, b billing.LegacyInstallmentGraph, want bool) {
		proof, err := InstallmentProof(a, b)
		require(t, err)
		require(t, pool.WithinTransaction(ctx, func(tx database.Transaction) error {
			ap, am, err := academy.InspectLegacyInstallmentEnrollment(ctx, tx, a, proof)
			if err != nil {
				return err
			}
			bp, bm, err := billing.InspectLegacyInstallments(ctx, tx, b)
			if err != nil {
				return err
			}
			if !ap || !bp || (am && bm) != want {
				t.Fatal("exact installment comparison failed", ap, am, bp, bm, want)
			}
			return nil
		}))
	}
	p, a, b := newCandidate(100, true)
	if err := write(p, a, b); !errors.Is(err, ErrIdentityProvenance) {
		t.Fatal("non-imported Identity accepted", err)
	}
	importIdentity(p)
	require(t, write(p, a, b))
	inspect(a, b, true)
	if err := write(p, a, b); err == nil {
		t.Fatal("existing graph adopted")
	}
	var pointer string
	require(t, pool.QueryRow(ctx, `SELECT payment_lock_id::text FROM academy.enrollments WHERE id=$1::uuid`, a.Enrollment.Enrollment.ID).Scan(&pointer))
	if pointer != string(a.Lock.ID) {
		t.Fatal("historical lock not attached")
	}
	for _, sql := range []string{`UPDATE academy.legacy_installment_enrollment_receipts SET initial_digest=initial_digest`, `DELETE FROM academy.legacy_installment_enrollment_receipts`, `UPDATE academy.enrollment_payment_locks SET installment_id=gen_random_uuid()`, `UPDATE academy.applications SET payment_confirmed_at=payment_confirmed_at+interval '1 minute',updated_at=updated_at+interval '1 minute'`} {
		if _, err := pool.Exec(ctx, sql); err == nil {
			t.Fatal("immutable historical binding changed", sql)
		}
	}
	for _, amount := range []int64{80, 200} {
		p2, a2, b2 := newCandidate(amount, false)
		importIdentity(p2)
		require(t, write(p2, a2, b2))
		inspect(a2, b2, true)
	}
	// Competing writers cannot adopt the winner's existing graph.
	p3, a3, b3 := newCandidate(100, false)
	importIdentity(p3)
	var wg sync.WaitGroup
	results := make(chan error, 4)
	for range 4 {
		wg.Add(1)
		go func() { defer wg.Done(); results <- write(p3, a3, b3) }()
	}
	wg.Wait()
	close(results)
	winners := 0
	for err := range results {
		if err == nil {
			winners++
		}
	}
	if winners != 1 {
		t.Fatal("concurrent writers", winners)
	}
	// Caller journal failure AFTER both domains rolls back every new row.
	p4, a4, b4 := newCandidate(100, true)
	importIdentity(p4)
	abort := errors.New("journal failure")
	err := pool.WithinTransaction(ctx, func(tx database.Transaction) error {
		if err := InsertInstallmentEnrollment(ctx, tx, p4, a4, b4, time.Now().UTC().Truncate(time.Microsecond)); err != nil {
			return err
		}
		return abort
	})
	if !errors.Is(err, abort) {
		t.Fatal("journal failure lost", err)
	}
	var exists bool
	require(t, pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM billing.payments WHERE id=$1::uuid) OR EXISTS(SELECT 1 FROM academy.applications WHERE id=$2::uuid) OR EXISTS(SELECT 1 FROM academy.enrollment_payment_locks WHERE id=$3::uuid)`, b4.Payment.Payment.ID, a4.Enrollment.Application.ID, a4.Lock.ID).Scan(&exists))
	if exists {
		t.Fatal("partial graph survived")
	}
	// Last-proof failure also rolls back both domains.
	_, err = pool.Exec(ctx, `CREATE FUNCTION academy.reject_installment_proof_test() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'injected proof failure' USING ERRCODE='23514'; END; $$; CREATE TRIGGER reject_installment_proof_test BEFORE INSERT ON academy.legacy_installment_enrollment_receipts FOR EACH ROW EXECUTE FUNCTION academy.reject_installment_proof_test()`)
	require(t, err)
	if err = write(p4, a4, b4); !errors.Is(err, academy.ErrLegacyEnrollmentConflict) {
		t.Fatal("last-proof failure missing", err)
	}
	_, err = pool.Exec(ctx, `DROP TRIGGER reject_installment_proof_test ON academy.legacy_installment_enrollment_receipts; DROP FUNCTION academy.reject_installment_proof_test()`)
	require(t, err)
	var payments, apps, locks, proofs, events, roles int
	require(t, pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM billing.payments),(SELECT count(*) FROM academy.applications),(SELECT count(*) FROM academy.enrollment_payment_locks),(SELECT count(*) FROM academy.legacy_installment_enrollment_receipts),(SELECT count(*) FROM shared.outbox_events),(SELECT count(*) FROM auth.role_assignments)`).Scan(&payments, &apps, &locks, &proofs, &events, &roles))
	if payments != 4 || apps != 4 || locks != 1 || proofs != 4 || events != 0 || roles != 0 {
		t.Fatal("unexpected graph/side effects", payments, apps, locks, proofs, events, roles)
	}
	// Actual new settlement ledger + durable outbox event uses the unchanged live
	// handler to release an imported lock; the immutable initial proof survives.
	paidAt := a.Lock.LockedAt.Add(time.Hour)
	pay := b.Payment.Payment
	tr, err := billing.NewTransaction(billing.TransactionID(uuid.NewString()), pay, billing.PaymentProviderPaystack, "LIVE-"+uuid.NewString(), billing.Money{MinorUnits: 100, Currency: billing.CurrencyNGN}, paidAt)
	require(t, err)
	require(t, tr.Succeed("LIVE-"+uuid.NewString(), "card", tr.Amount, billing.Money{Currency: billing.CurrencyNGN}, paidAt))
	allocation, err := pay.AllocateTransaction(billing.AllocationID(uuid.NewString()), tr, tr.Amount, paidAt)
	require(t, err)
	receipt, err := billing.NewReceipt(billing.ReceiptID(uuid.NewString()), "KYN-"+strings.ToUpper(uuid.NewString()), tr, paidAt)
	require(t, err)
	event, err := billing.NewPaymentReceivedEvent(pay, tr, receipt, allocation)
	require(t, err)
	var stored outbox.StoredEvent
	require(t, pool.WithinTransaction(ctx, func(tx database.Transaction) error {
		if _, err := tx.Exec(ctx, `INSERT INTO billing.transactions(id,payment_id,provider,provider_reference,provider_transaction_id,channel,amount_minor,fee_minor,currency,status,status_changed_at,succeeded_at,created_at,updated_at) VALUES($1::uuid,$2::uuid,$3,$4,$5,$6,$7,0,$8,$9,$10,$10,$10,$10)`, tr.ID, tr.PaymentID, tr.Provider, tr.ProviderReference, tr.ProviderTransactionID, tr.Channel, tr.Amount.MinorUnits, tr.Amount.Currency, tr.Status, paidAt); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO billing.allocations(id,payment_id,transaction_id,amount_minor,currency,allocated_at,created_at) VALUES($1::uuid,$2::uuid,$3::uuid,$4,$5,$6,$6)`, allocation.ID, allocation.PaymentID, allocation.TransactionID, allocation.Amount.MinorUnits, allocation.Amount.Currency, paidAt); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE billing.payments SET allocated_amount_minor=$2,status=$3,status_changed_at=$4,paid_at=$5,updated_at=$4 WHERE id=$1::uuid`, pay.ID, pay.AllocatedAmount.MinorUnits, pay.Status, pay.StatusChangedAt, pay.PaidAt); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO billing.receipts(id,number,payment_id,transaction_id,amount_minor,currency,issued_at,created_at) VALUES($1::uuid,$2,$3::uuid,$4::uuid,$5,$6,$7,$7)`, receipt.ID, receipt.Number, receipt.PaymentID, receipt.TransactionID, receipt.Amount.MinorUnits, receipt.Amount.Currency, paidAt); err != nil {
			return err
		}
		var err error
		stored, err = outbox.NewRepository(tx).Enqueue(ctx, event)
		return err
	}))
	handler, err := installmentbilling.NewHandler(pool)
	require(t, err)
	require(t, handler.Handle(ctx, stored))
	require(t, handler.Handle(ctx, stored))
	var released, proofKept bool
	require(t, pool.QueryRow(ctx, `SELECT e.payment_lock_id IS NULL AND l.released_by_event_id=$2::uuid AND l.released_at=$3,r.initial_lock_id=l.id AND r.initial_locked_at=l.locked_at FROM academy.enrollments e JOIN academy.enrollment_payment_locks l ON l.enrollment_id=e.id JOIN academy.legacy_installment_enrollment_receipts r ON r.enrollment_id=e.id WHERE e.id=$1::uuid`, a.Enrollment.Enrollment.ID, stored.ID, paidAt).Scan(&released, &proofKept))
	if !released || !proofKept {
		t.Fatal("live lock release or initial provenance failed")
	}
	inspect(a, b, false)
	// Current capacity (not backdated capacity) is checked after Billing inserts.
	_, err = pool.Exec(ctx, `UPDATE academy.cohorts SET capacity=4 WHERE id=$1::uuid`, cat.Cohort.ID)
	require(t, err)
	if err = write(p4, a4, b4); !errors.Is(err, academy.ErrCohortCapacityReached) {
		t.Fatal("capacity guard failed", err)
	}
	// Later native lifecycle changes make exact comparison fail; never repair.
	_, err = pool.Exec(ctx, `UPDATE academy.application_profiles SET first_name='Changed' WHERE application_id=$1::uuid`, a.Enrollment.Application.ID)
	require(t, err)
	inspect(a, b, false)
	engine, err := migration.New(db.URL(), migrations.Files)
	require(t, err)
	defer engine.Close()
	state, err := engine.Run(ctx, migration.Command{Direction: migration.DirectionVersion})
	require(t, err)
	if _, err = engine.Run(ctx, migration.Command{Direction: migration.DirectionDown, Steps: int(state.Version) - 42}); err == nil {
		t.Fatal("populated provenance downgrade succeeded")
	}
	require(t, pool.QueryRow(ctx, `SELECT count(*) FROM academy.legacy_installment_enrollment_receipts`).Scan(&proofs))
	if proofs != 4 {
		t.Fatal("failed downgrade destroyed provenance", proofs)
	}
}
