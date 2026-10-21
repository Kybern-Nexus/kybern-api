package v1import

import (
	"context"
	"slices"
	"testing"
)

func matchingFinancialReportFixture() FinancialTargetReconciliationReport {
	return FinancialTargetReconciliationReport{
		PaymentSourceCoverageValid: true, SourceAmountsAccounted: true,
		BillingSourceCoverageValid: true, ApplicationFinancialSourceValid: true,
		WaitlistFinancialSourceValid: true, SourceFeeCoverageComplete: true,
		TargetCompared: true, TargetAmountCoverageValid: true,
		TargetFeeCoverageValid: true, TargetObligationCoverageValid: true,
	}
}

func TestFinancialReconciliationBlockersPreserveScopeLimits(t *testing.T) {
	r := matchingFinancialReportFixture()
	want := []FinancialReconciliationBlocker{
		{Category: "scope", Code: "external_authenticity_not_established_by_report"},
		{Category: "scope", Code: "artifact_integrity_not_checked_by_target_report"},
	}
	if got := financialReconciliationBlockers(r); !slices.Equal(got, want) {
		t.Fatalf("matching graphs lost scope limitations: %+v", got)
	}
	// An explicitly reviewed same-payment alias is not an unresolved hold.
	// An unrelated held student without financial write rows is not one either.
	r.SamePaymentAliasRows, r.RowsNotComparedWithTarget, r.HeldStudents = 2, 2, 1
	if got := financialReconciliationBlockers(r); !slices.Equal(got, want) {
		t.Fatalf("reviewed aliases/unrelated held students were misclassified: %+v", got)
	}
	r.SourceWaitlistRows = 1
	want = append(want, FinancialReconciliationBlocker{Category: "scope", Code: "original_application_target_coverage_outside_financial_run"})
	if got := financialReconciliationBlockers(r); !slices.Equal(got, want) {
		t.Fatalf("original waitlist target coverage was silently assumed: %+v", got)
	}
	r.SourceWaitlistRows, r.SourceApplicationRows = 0, 1
	if got := financialReconciliationBlockers(r); !slices.Equal(got, want) {
		t.Fatalf("original paid/pending application coverage was silently assumed: %+v", got)
	}
}

func TestFinancialReconciliationBlockersClassifyEveryControl(t *testing.T) {
	for _, tc := range []struct {
		category, code string
		change         func(*FinancialTargetReconciliationReport)
	}{
		{"held", "tuition_rows_held", func(r *FinancialTargetReconciliationReport) { r.TuitionHeldRows = 1 }},
		{"held", "duplicate_payment_rows_held", func(r *FinancialTargetReconciliationReport) { r.DuplicateRowsHeld = 1 }},
		{"held", "payment_allocation_rows_held", func(r *FinancialTargetReconciliationReport) { r.PlanAllocationHeldRows = 1 }},
		{"held", "student_financial_write_rows_held", func(r *FinancialTargetReconciliationReport) { r.StudentWriteHeldRows = 1 }},
		{"held", "student_financial_write_rows_held", func(r *FinancialTargetReconciliationReport) { r.WriteHeldObligationRows = 1 }},
		{"source", "payment_source_coverage_incomplete", func(r *FinancialTargetReconciliationReport) { r.PaymentSourceCoverageValid = false }},
		{"source", "payment_source_coverage_incomplete", func(r *FinancialTargetReconciliationReport) { r.SourceAmountsAccounted = false }},
		{"source", "obligation_source_coverage_incomplete", func(r *FinancialTargetReconciliationReport) { r.BillingSourceCoverageValid = false }},
		{"source", "application_financial_source_discrepancies", func(r *FinancialTargetReconciliationReport) { r.ApplicationFinancialSourceValid = false }},
		{"source", "waitlist_financial_source_discrepancies", func(r *FinancialTargetReconciliationReport) { r.WaitlistFinancialSourceValid = false }},
		{"source", "source_fee_coverage_incomplete", func(r *FinancialTargetReconciliationReport) { r.SourceFeeCoverageComplete = false }},
		{"target", "target_graphs_do_not_match", func(r *FinancialTargetReconciliationReport) { r.TargetCompared = false }},
		{"target", "target_payment_amount_coverage_incomplete", func(r *FinancialTargetReconciliationReport) { r.TargetAmountCoverageValid = false }},
		{"target", "target_fee_net_coverage_incomplete", func(r *FinancialTargetReconciliationReport) { r.TargetFeeCoverageValid = false }},
		{"target", "target_obligation_amount_coverage_incomplete", func(r *FinancialTargetReconciliationReport) { r.TargetObligationCoverageValid = false }},
	} {
		t.Run(tc.code, func(t *testing.T) {
			r := matchingFinancialReportFixture()
			tc.change(&r)
			got := financialReconciliationBlockers(r)
			if len(got) != 3 || got[2] != (FinancialReconciliationBlocker{Category: tc.category, Code: tc.code}) {
				t.Fatalf("incorrect classification: %+v", got)
			}
		})
	}
}

func TestFinancialReconciliationBlockersAreStableAndUnique(t *testing.T) {
	r := FinancialTargetReconciliationReport{SourceApplicationRows: 1, SourceWaitlistRows: 1,
		TuitionHeldRows: 1, DuplicateRowsHeld: 1, PlanAllocationHeldRows: 1,
		StudentWriteHeldRows: 1, WriteHeldObligationRows: 1}
	got := financialReconciliationBlockers(r)
	if len(got) != 16 || !slices.Equal(got, financialReconciliationBlockers(r)) {
		t.Fatalf("unstable or incomplete blocker set: %+v", got)
	}
	seen := map[FinancialReconciliationBlocker]bool{}
	for _, blocker := range got {
		if seen[blocker] {
			t.Fatal("duplicate blocker", blocker)
		}
		seen[blocker] = true
	}
}

func TestFinancialReconciliationIncompleteReportDoesNotClaimAssessment(t *testing.T) {
	r, err := ReconcileFinancialTarget(context.Background(), VerifiedAcademyApplyApproval{}, "", "")
	want := []FinancialReconciliationBlocker{{Category: "report", Code: "report_not_completed"}}
	if err != ErrConfig || r.Status != "blocked" || r.TargetCompared || r.FinanciallyReconciled || r.FullMigrationComplete || !slices.Equal(r.ReconciliationBlockers, want) {
		t.Fatalf("incomplete report claimed a finished assessment: %+v, %v", r, err)
	}
}

func assertFinancialBlocker(t *testing.T, r FinancialTargetReconciliationReport, category, code string, present bool) {
	t.Helper()
	if slices.Contains(r.ReconciliationBlockers, FinancialReconciliationBlocker{Category: category, Code: code}) != present {
		t.Fatalf("blocker %s/%s present=%t: %+v", category, code, present, r.ReconciliationBlockers)
	}
}
