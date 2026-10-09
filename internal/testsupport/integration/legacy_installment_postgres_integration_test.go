package integration_test

import (
	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/installmentbilling"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"github.com/google/uuid"
	"testing"
	"time"
)

func TestLegacyInstallmentLiveActivationAgainstPostgreSQL(t *testing.T) {
	db := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	pool := db.OpenPool(t)
	ctx := t.Context()
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	p, err := billing.NewPayment(billing.PaymentID(uuid.NewString()), billing.UserID(uuid.NewString()), billing.PaymentPurposeAcademyEnrollment, billing.SubjectID(uuid.NewString()), billing.Money{MinorUnits: 200, Currency: billing.CurrencyNGN}, at)
	if err != nil {
		t.Fatal(err)
	}
	plan, rows, err := billing.NewInstallmentPlan(billing.InstallmentPlanID(uuid.NewString()), p, billing.InstallmentPlanTerms{InitialAmount: billing.Money{MinorUnits: 80, Currency: billing.CurrencyNGN}, Count: 3, IntervalDays: 30, GraceDays: 3, CohortStartsAt: at.Add(24 * time.Hour)}, []billing.InstallmentID{billing.InstallmentID(uuid.NewString()), billing.InstallmentID(uuid.NewString()), billing.InstallmentID(uuid.NewString())}, at)
	if err != nil {
		t.Fatal(err)
	}
	g := billing.LegacyInstallmentGraph{Payment: billing.LegacyPaymentGraph{Payment: p}, Plan: plan, Installments: rows, SnapshotAt: at.Add(time.Minute)}
	err = pool.WithinTransaction(ctx, func(tx database.Transaction) error {
		if err := billing.LockLegacyInstallments(ctx, tx); err != nil {
			return err
		}
		return billing.ImportLegacyInstallments(ctx, tx, g)
	})
	if err != nil {
		t.Fatal(err)
	}
	event := settleInstallmentFixture(t, ctx, pool, p.ID, 80, at.Add(2*time.Minute), "e1000000-0000-4000-8000-000000000001")
	handler, err := installmentbilling.NewHandler(pool)
	if err != nil {
		t.Fatal(err)
	}
	if err = handler.Handle(ctx, event); err != nil {
		t.Fatal(err)
	}
	var status, activation string
	var initial *time.Time
	var paid int
	if err = pool.QueryRow(ctx, `SELECT p.status,p.activation_event_id::text,r.initial_activated_at,(SELECT count(*) FROM billing.installments WHERE plan_id=p.id AND status='paid') FROM billing.installment_plans p JOIN billing.legacy_installment_receipts r ON r.plan_id=p.id WHERE p.id=$1::uuid`, plan.ID).Scan(&status, &activation, &initial, &paid); err != nil {
		t.Fatal(err)
	}
	if status != "active" || activation != event.ID || initial != nil || paid != 1 {
		t.Fatal("pending historical plan did not activate from real live event", status, activation, initial, paid)
	}
	if err = handler.Handle(ctx, event); err != nil {
		t.Fatal("live replay failed", err)
	}
}
