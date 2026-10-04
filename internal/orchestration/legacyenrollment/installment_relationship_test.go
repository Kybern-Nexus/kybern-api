package legacyenrollment

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/google/uuid"
)

func installmentRelationshipFixture(t *testing.T, amount int64, overdue bool) (academy.LegacyInstallmentEnrollmentGraph, billing.LegacyInstallmentGraph) {
	t.Helper()
	cat := catalogueFixture(t)
	return installmentRelationshipForCatalogue(t, cat, amount, overdue)
}

func installmentRelationshipForCatalogue(t *testing.T, cat academy.LegacyCatalogueGraph, amount int64, overdue bool) (academy.LegacyInstallmentEnrollmentGraph, billing.LegacyInstallmentGraph) {
	t.Helper()
	_, a, _ := relationshipFixture(t, cat)
	a.Application.PaymentPlan = academy.PaymentPlanInstallments
	at := a.Application.CreatedAt
	paid := *a.Application.PaymentConfirmedAt
	p, err := billing.NewPayment(billing.PaymentID(uuid.NewString()), billing.UserID(a.Application.ApplicantUserID), billing.PaymentPurposeAcademyEnrollment, billing.SubjectID(a.Application.ID), billing.Money{MinorUnits: 200, Currency: billing.CurrencyNGN}, at)
	require(t, err)
	plan, rows, err := billing.NewInstallmentPlan(billing.InstallmentPlanID(uuid.NewString()), p, billing.InstallmentPlanTerms{InitialAmount: billing.Money{MinorUnits: 80, Currency: billing.CurrencyNGN}, Count: 3, IntervalDays: 30, GraceDays: 3, CohortStartsAt: cat.Cohort.StartsAt}, []billing.InstallmentID{billing.InstallmentID(uuid.NewString()), billing.InstallmentID(uuid.NewString()), billing.InstallmentID(uuid.NewString())}, at)
	require(t, err)
	var collections []billing.LegacyPaymentCollection
	if amount > 0 {
		tr, err := billing.NewTransaction(billing.TransactionID(uuid.NewString()), p, billing.PaymentProviderPaystack, "MIG-"+uuid.NewString(), billing.Money{MinorUnits: amount, Currency: billing.CurrencyNGN}, at)
		require(t, err)
		require(t, tr.Succeed("LEGACY-"+uuid.NewString(), "legacy_import", tr.Amount, billing.Money{Currency: billing.CurrencyNGN}, paid))
		allocation, err := p.AllocateTransaction(billing.AllocationID(uuid.NewString()), tr, tr.Amount, paid)
		require(t, err)
		receipt, err := billing.NewReceipt(billing.ReceiptID(uuid.NewString()), "MIG-"+strings.ToUpper(uuid.NewString()), tr, paid)
		require(t, err)
		collections = append(collections, billing.LegacyPaymentCollection{Transaction: tr, Allocation: allocation, Receipt: receipt})
	}
	if amount >= 80 {
		plan.ActivatedAt = &paid
		plan.Status = billing.InstallmentPlanStatusActive
		plan.UpdatedAt = paid
		if amount == 200 {
			plan.Status = billing.InstallmentPlanStatusPaid
			plan.CompletedAt = &paid
		}
		for i := range rows {
			r := &rows[i]
			due := paid
			if i > 0 {
				due = cat.Cohort.StartsAt.AddDate(0, 0, 30*i)
			}
			r.DueAt = &due
			r.Status = billing.InstallmentStatusDue
			r.UpdatedAt = paid
			if amount >= r.CumulativeDueMinor {
				r.Status = billing.InstallmentStatusPaid
				r.PaidAt = &paid
			}
		}
	}
	snapshot := paid.Add(time.Hour)
	ag := academy.LegacyInstallmentEnrollmentGraph{Enrollment: a}
	if overdue {
		locked := rows[1].DueAt.AddDate(0, 0, 3).Add(time.Second)
		rows[1].Status = billing.InstallmentStatusOverdue
		rows[1].OverdueAt = &locked
		rows[1].UpdatedAt = locked
		plan.UpdatedAt = locked
		snapshot = locked
		id := academy.EnrollmentPaymentLockID(uuid.NewString())
		ag.Enrollment.Enrollment.PaymentLockID = &id
		ag.Enrollment.Enrollment.UpdatedAt = locked
		ag.Lock = &academy.LegacyCurrentPaymentLock{ID: id, EnrollmentID: a.Enrollment.ID, InstallmentID: string(rows[1].ID), LockedAt: locked}
	}
	bg := billing.LegacyInstallmentGraph{Payment: billing.LegacyPaymentGraph{Payment: p, Collections: collections}, Plan: plan, Installments: rows, SnapshotAt: snapshot}
	require(t, bg.Validate())
	require(t, ag.Validate())
	return ag, bg
}

func TestInstallmentEnrollmentRelationship(t *testing.T) {
	for _, amount := range []int64{80, 100, 200} {
		a, b := installmentRelationshipFixture(t, amount, false)
		require(t, ValidateInstallmentEnrollment(a, b))
	}
	a, b := installmentRelationshipFixture(t, 100, true)
	require(t, ValidateInstallmentEnrollment(a, b))
	if a.Enrollment.Enrollment.CanAccess() {
		t.Fatal("payment lock grants learning access")
	}
	a.Enrollment.Enrollment.Status = academy.EnrollmentStatusSuspended
	a.Enrollment.Enrollment.SuspendedAt = &a.Lock.LockedAt
	a.Enrollment.Enrollment.SuspensionReason = "Reviewed manual suspension"
	a.Enrollment.Enrollment.StatusChangedAt = a.Lock.LockedAt
	require(t, ValidateInstallmentEnrollment(a, b))
	if a.Enrollment.Enrollment.CanAccess() {
		t.Fatal("manual suspension or lock bypassed")
	}
	for _, amount := range []int64{0, 50} {
		a, b := installmentRelationshipFixture(t, amount, false)
		if !errors.Is(ValidateInstallmentEnrollment(a, b), ErrInstallmentRelationship) {
			t.Fatal("sub-initial enrollment accepted")
		}
	}
	if fmt.Sprintf("%+v", a) != "[REDACTED LEGACY INSTALLMENT ENROLLMENT]" || fmt.Sprintf("%+v", a.Lock) != "[REDACTED LEGACY CURRENT PAYMENT LOCK]" {
		t.Fatal("candidate leaks")
	}
}

func TestInstallmentEnrollmentRejectsMismatchedEvidence(t *testing.T) {
	a, b := installmentRelationshipFixture(t, 100, true)
	raw, err := json.Marshal(struct {
		A academy.LegacyInstallmentEnrollmentGraph
		B billing.LegacyInstallmentGraph
	}{a, b})
	require(t, err)
	for name, change := range map[string]func(*academy.LegacyInstallmentEnrollmentGraph, *billing.LegacyInstallmentGraph){
		"payer": func(a *academy.LegacyInstallmentEnrollmentGraph, b *billing.LegacyInstallmentGraph) {
			b.Payment.Payment.PayerUserID = billing.UserID(uuid.NewString())
		},
		"application": func(a *academy.LegacyInstallmentEnrollmentGraph, b *billing.LegacyInstallmentGraph) {
			b.Payment.Payment.SubjectID = billing.SubjectID(uuid.NewString())
		},
		"full-payment plan": func(a *academy.LegacyInstallmentEnrollmentGraph, b *billing.LegacyInstallmentGraph) {
			a.Enrollment.Application.PaymentPlan = academy.PaymentPlanFull
		},
		"activation instant": func(a *academy.LegacyInstallmentEnrollmentGraph, b *billing.LegacyInstallmentGraph) {
			at := a.Enrollment.Application.PaymentConfirmedAt.Add(-time.Minute)
			a.Enrollment.Application.PaymentConfirmedAt = &at
		},
		"missing lock": func(a *academy.LegacyInstallmentEnrollmentGraph, b *billing.LegacyInstallmentGraph) {
			a.Lock = nil
			a.Enrollment.Enrollment.PaymentLockID = nil
		},
		"wrong installment": func(a *academy.LegacyInstallmentEnrollmentGraph, b *billing.LegacyInstallmentGraph) {
			a.Lock.InstallmentID = string(b.Installments[0].ID)
		},
		"unrelated enrollment": func(a *academy.LegacyInstallmentEnrollmentGraph, b *billing.LegacyInstallmentGraph) {
			a.Lock.EnrollmentID = academy.EnrollmentID(uuid.NewString())
		},
		"wrong pointer": func(a *academy.LegacyInstallmentEnrollmentGraph, b *billing.LegacyInstallmentGraph) {
			id := academy.EnrollmentPaymentLockID(uuid.NewString())
			a.Enrollment.Enrollment.PaymentLockID = &id
		},
		"before overdue": func(a *academy.LegacyInstallmentEnrollmentGraph, b *billing.LegacyInstallmentGraph) {
			a.Lock.LockedAt = a.Lock.LockedAt.Add(-time.Second)
		},
		"future lock": func(a *academy.LegacyInstallmentEnrollmentGraph, b *billing.LegacyInstallmentGraph) {
			a.Lock.LockedAt = a.Lock.LockedAt.Add(time.Second)
			a.Enrollment.Enrollment.UpdatedAt = a.Lock.LockedAt
		},
		"future profile": func(a *academy.LegacyInstallmentEnrollmentGraph, b *billing.LegacyInstallmentGraph) {
			a.Enrollment.Profile.UpdatedAt = b.SnapshotAt.Add(time.Second)
		},
		"precision": func(a *academy.LegacyInstallmentEnrollmentGraph, b *billing.LegacyInstallmentGraph) {
			a.Lock.LockedAt = a.Lock.LockedAt.Add(time.Nanosecond)
		},
		"pre-submission settlement": func(a *academy.LegacyInstallmentEnrollmentGraph, b *billing.LegacyInstallmentGraph) {
			at := a.Enrollment.Application.PaymentConfirmedAt.Add(time.Second)
			a.Enrollment.Application.SubmittedAt = &at
		},
	} {
		t.Run(name, func(t *testing.T) {
			var g struct {
				A academy.LegacyInstallmentEnrollmentGraph
				B billing.LegacyInstallmentGraph
			}
			require(t, json.Unmarshal(raw, &g))
			change(&g.A, &g.B)
			if ValidateInstallmentEnrollment(g.A, g.B) == nil {
				t.Fatal("invalid relationship accepted")
			}
		})
	}
	a, b = installmentRelationshipFixture(t, 200, false)
	id := academy.EnrollmentPaymentLockID(uuid.NewString())
	a.Enrollment.Enrollment.PaymentLockID = &id
	a.Lock = &academy.LegacyCurrentPaymentLock{ID: id, EnrollmentID: a.Enrollment.Enrollment.ID, InstallmentID: string(b.Installments[0].ID), LockedAt: a.Enrollment.Enrollment.UpdatedAt}
	if ValidateInstallmentEnrollment(a, b) == nil {
		t.Fatal("fully settled plan gained a fabricated active lock")
	}
}

func TestInstallmentEnrollmentRejectsPreSubmissionPartialCollection(t *testing.T) {
	a, b := installmentRelationshipFixture(t, 100, false)
	submitted := a.Enrollment.Application.StartedAt.Add(time.Minute)
	a.Enrollment.Application.SubmittedAt = &submitted
	first := b.Payment.Collections[0]
	second := b.Payment.Collections[0]
	early := submitted.Add(-time.Second)
	first.Transaction.Amount.MinorUnits = 50
	first.Transaction.SucceededAt = &early
	first.Transaction.UpdatedAt = early
	first.Transaction.StatusChangedAt = early
	first.Allocation.Amount.MinorUnits = 50
	first.Allocation.AllocatedAt = early
	first.Allocation.CreatedAt = early
	first.Receipt.Amount.MinorUnits = 50
	first.Receipt.IssuedAt = early
	first.Receipt.CreatedAt = early
	second.Transaction.ID = billing.TransactionID(uuid.NewString())
	second.Transaction.ProviderReference = "LATE-" + uuid.NewString()
	second.Transaction.ProviderTransactionID = "LATE-" + uuid.NewString()
	second.Transaction.Amount.MinorUnits = 50
	second.Allocation.ID = billing.AllocationID(uuid.NewString())
	second.Allocation.TransactionID = second.Transaction.ID
	second.Allocation.Amount.MinorUnits = 50
	second.Receipt.ID = billing.ReceiptID(uuid.NewString())
	second.Receipt.TransactionID = second.Transaction.ID
	second.Receipt.Number = "MIG-" + strings.ToUpper(uuid.NewString())
	second.Receipt.Amount.MinorUnits = 50
	pay := b.Payment.Payment
	pay, err := billing.NewPayment(pay.ID, pay.PayerUserID, pay.Purpose, pay.SubjectID, pay.AmountDue, pay.CreatedAt)
	require(t, err)
	first.Allocation, err = pay.AllocateTransaction(first.Allocation.ID, first.Transaction, first.Transaction.Amount, early)
	require(t, err)
	second.Allocation, err = pay.AllocateTransaction(second.Allocation.ID, second.Transaction, second.Transaction.Amount, second.Allocation.AllocatedAt)
	require(t, err)
	b.Payment.Payment = pay
	b.Payment.Collections = []billing.LegacyPaymentCollection{first, second}
	require(t, a.Validate())
	require(t, b.Validate())
	if ValidateInstallmentEnrollment(a, b) == nil {
		t.Fatal("earlier partial collection accepted even though threshold crossing followed submission")
	}
}
