package v1import

// FinancialReconciliationBlocker is a fixed, aggregate-only reason why this
// scoped report cannot establish full reconciliation. Scope limitations do not
// assert that evidence is missing or invalid in a separately verified report.
type FinancialReconciliationBlocker struct {
	Category string `json:"category"`
	Code     string `json:"code"`
}

func financialReconciliationBlockers(r FinancialTargetReconciliationReport) []FinancialReconciliationBlocker {
	// These checks are deliberately outside this command. Never turn a
	// matching imported subset into provider authenticity or artifact proof.
	blockers := []FinancialReconciliationBlocker{
		{Category: "scope", Code: "external_authenticity_not_established_by_report"},
		{Category: "scope", Code: "artifact_integrity_not_checked_by_target_report"},
	}
	add := func(condition bool, category, code string) {
		if condition {
			blockers = append(blockers, FinancialReconciliationBlocker{Category: category, Code: code})
		}
	}
	add(r.SourceApplicationRows > 0 || r.SourceWaitlistRows > 0, "scope", "original_application_target_coverage_outside_financial_run")
	add(r.TuitionHeldRows > 0, "held", "tuition_rows_held")
	add(r.DuplicateRowsHeld > 0, "held", "duplicate_payment_rows_held")
	add(r.PlanAllocationHeldRows > 0, "held", "payment_allocation_rows_held")
	add(r.StudentWriteHeldRows > 0 || r.WriteHeldObligationRows > 0, "held", "student_financial_write_rows_held")
	add(!r.PaymentSourceCoverageValid || !r.SourceAmountsAccounted, "source", "payment_source_coverage_incomplete")
	add(!r.BillingSourceCoverageValid, "source", "obligation_source_coverage_incomplete")
	add(!r.ApplicationFinancialSourceValid, "source", "application_financial_source_discrepancies")
	add(!r.WaitlistFinancialSourceValid, "source", "waitlist_financial_source_discrepancies")
	add(!r.SourceFeeCoverageComplete, "source", "source_fee_coverage_incomplete")
	add(!r.TargetCompared, "target", "target_graphs_do_not_match")
	add(!r.TargetAmountCoverageValid, "target", "target_payment_amount_coverage_incomplete")
	add(!r.TargetFeeCoverageValid, "target", "target_fee_net_coverage_incomplete")
	add(!r.TargetObligationCoverageValid, "target", "target_obligation_amount_coverage_incomplete")
	return blockers
}
