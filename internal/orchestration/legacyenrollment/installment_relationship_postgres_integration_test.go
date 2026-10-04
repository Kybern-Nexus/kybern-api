package legacyenrollment

import (
	"errors"
	"testing"

	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

// This exercises compatibility with real native Billing storage and caller
// rollback. It is deliberately NOT an Academy writer or signed import test.
func TestInstallmentRelationshipAgainstPostgreSQL(t *testing.T) {
	db := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	pool := db.OpenPool(t)
	ctx := t.Context()
	for _, scenario := range []struct {
		amount  int64
		overdue bool
	}{{100, false}, {200, false}, {100, true}} {
		a, b := installmentRelationshipFixture(t, scenario.amount, scenario.overdue)
		require(t, ValidateInstallmentEnrollment(a, b))
		require(t, pool.WithinTransaction(ctx, func(tx database.Transaction) error {
			if err := billing.LockLegacyInstallments(ctx, tx); err != nil {
				return err
			}
			return billing.ImportLegacyInstallments(ctx, tx, b)
		}))
		require(t, pool.WithinTransaction(ctx, func(tx database.Transaction) error {
			present, matches, err := billing.InspectLegacyInstallments(ctx, tx, b)
			if err != nil {
				return err
			}
			if !present || !matches {
				t.Fatal("native persisted graph differs from compatible candidate")
			}
			return ValidateInstallmentEnrollment(a, b)
		}))
	}
	a, b := installmentRelationshipFixture(t, 100, true)
	a.Lock = nil
	a.Enrollment.Enrollment.PaymentLockID = nil
	err := pool.WithinTransaction(ctx, func(tx database.Transaction) error {
		if err := billing.LockLegacyInstallments(ctx, tx); err != nil {
			return err
		}
		if err := billing.ImportLegacyInstallments(ctx, tx, b); err != nil {
			return err
		}
		return ValidateInstallmentEnrollment(a, b)
	})
	if !errors.Is(err, ErrInstallmentRelationship) {
		t.Fatal("missing lock did not abort caller transaction", err)
	}
	var payments, plans, apps, enrollments, locks, events int
	require(t, pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM billing.payments),(SELECT count(*) FROM billing.installment_plans),(SELECT count(*) FROM academy.applications),(SELECT count(*) FROM academy.enrollments),(SELECT count(*) FROM academy.enrollment_payment_locks),(SELECT count(*) FROM shared.outbox_events)`).Scan(&payments, &plans, &apps, &enrollments, &locks, &events))
	if payments != 3 || plans != 3 || apps != 0 || enrollments != 0 || locks != 0 || events != 0 {
		t.Fatal("unexpected side effects or failed rollback", payments, plans, apps, enrollments, locks, events)
	}
}
