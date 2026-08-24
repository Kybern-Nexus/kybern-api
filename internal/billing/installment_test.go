package billing

import (
	"testing"
	"time"
)

func TestNewInstallmentPlanSplitsRemainderWithoutLosingMinorUnits(t *testing.T) {
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	payment, err := NewPayment("11000000-0000-4000-8000-000000000001", "12000000-0000-4000-8000-000000000002", PaymentPurposeAcademyEnrollment, "13000000-0000-4000-8000-000000000003", Money{MinorUnits: 25_000_001, Currency: CurrencyNGN}, now)
	if err != nil {
		t.Fatal(err)
	}
	ids := []InstallmentID{"14000000-0000-4000-8000-000000000004", "15000000-0000-4000-8000-000000000005", "16000000-0000-4000-8000-000000000006"}
	plan, installments, err := NewInstallmentPlan("17000000-0000-4000-8000-000000000007", payment, InstallmentPlanTerms{InitialAmount: Money{MinorUnits: 10_000_000, Currency: CurrencyNGN}, Count: 3, IntervalDays: 30, GraceDays: 3, CohortStartsAt: now.Add(24 * time.Hour)}, ids, now)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Count != 3 || len(installments) != 3 || installments[0].AmountDue.MinorUnits != 10_000_000 || installments[1].AmountDue.MinorUnits != 7_500_001 || installments[2].AmountDue.MinorUnits != 7_500_000 || installments[2].CumulativeDueMinor != 25_000_001 {
		t.Fatalf("plan/installments = %+v / %+v", plan, installments)
	}
}

func TestInstallmentTermsRejectUnsafeBounds(t *testing.T) {
	total := Money{MinorUnits: 25_000_000, Currency: CurrencyNGN}
	base := InstallmentPlanTerms{InitialAmount: Money{MinorUnits: 10_000_000, Currency: CurrencyNGN}, Count: 3, IntervalDays: 30, GraceDays: 3, CohortStartsAt: time.Now()}
	for _, mutate := range []func(*InstallmentPlanTerms){func(v *InstallmentPlanTerms) { v.InitialAmount.MinorUnits = 25_000_000 }, func(v *InstallmentPlanTerms) { v.Count = 1 }, func(v *InstallmentPlanTerms) { v.IntervalDays = 6 }, func(v *InstallmentPlanTerms) { v.GraceDays = 31 }} {
		value := base
		mutate(&value)
		if value.Validate(total) == nil {
			t.Fatalf("unsafe terms accepted: %+v", value)
		}
	}
}
