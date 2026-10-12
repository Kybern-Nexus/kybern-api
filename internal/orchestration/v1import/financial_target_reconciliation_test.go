package v1import

import (
	"testing"

	"github.com/Kybern-Nexus/kybern-api/internal/billing"
)

func TestSummarizeFinancialPaymentCoverageAccountsForEverySourceRow(t *testing.T) {
	student := "00000000-0000-4000-8000-000000000001"
	waitlistID := "00000000-0000-4000-8000-000000000004"
	source := billing.LegacyFinancialSource{
		Payments:         []billing.LegacyFinancialPayment{{ID: "1"}, {ID: "2"}, {ID: "3"}},
		WaitlistPayments: []billing.LegacyFinancialPayment{{ID: waitlistID}},
	}
	intent := VerifiedFinancialWriteIntent{
		config: FinancialWriteIntent{Students: []FinancialWriteDecision{{SourceStudentID: student, Disposition: "propose_write"}}},
		plan: VerifiedFinancialPlanReview{payments: VerifiedFinancialEvidenceReview{
			evidence: FinancialEvidenceDocument{Rows: []billing.LegacyPaymentEvidence{{}, {}}},
			referenceReview: VerifiedFinancialReferenceReview{config: FinancialReferenceReview{Groups: []FinancialReferenceGroupDecision{{
				Disposition: "same_payment",
				Canonical:   &FinancialReferenceSourceRow{SourceTable: "payment_history", SourceID: "1"},
				Members:     []FinancialReferenceSourceRow{{SourceTable: "payment_history", SourceID: "1"}, {SourceTable: "payment_history", SourceID: "2"}},
			}}}},
		}, config: FinancialPlanReview{Allocations: []billing.LegacyAllocationProposal{
			{SourceTable: "payment_history", SourceID: "1", Disposition: "allocate", SourceStudentID: student},
			{SourceTable: "waitlist_transactions", SourceID: waitlistID, Disposition: "hold"},
		}}},
	}
	coverage, err := summarizeFinancialPaymentCoverage(source, intent, map[string]bool{
		"payment_history:2": true, // reviewed same-payment alias
		"payment_history:3": true, // unresolved duplicate group
	})
	if err != nil {
		t.Fatal(err)
	}
	if coverage.total != 4 || coverage.evidenceReviewed != 2 || coverage.samePaymentAliases != 1 || coverage.duplicateHeld != 1 || coverage.planHeld != 1 || coverage.writeHeld != 0 || coverage.proposed != 1 {
		t.Fatalf("unexpected payment coverage: %+v", coverage)
	}
}

func TestSummarizeFinancialPaymentCoverageRejectsUnaccountedRows(t *testing.T) {
	source := billing.LegacyFinancialSource{Payments: []billing.LegacyFinancialPayment{{ID: "1"}}}
	intent := VerifiedFinancialWriteIntent{}
	if _, err := summarizeFinancialPaymentCoverage(source, intent, nil); err == nil {
		t.Fatal("expected uncovered source row to fail")
	}
}
