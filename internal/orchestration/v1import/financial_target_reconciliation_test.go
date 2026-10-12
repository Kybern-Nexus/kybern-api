package v1import

import (
	"math"
	"testing"

	"github.com/Kybern-Nexus/kybern-api/internal/billing"
)

func TestSummarizeFinancialPaymentCoverageAccountsForEverySourceRow(t *testing.T) {
	student := "00000000-0000-4000-8000-000000000001"
	waitlistID := "00000000-0000-4000-8000-000000000004"
	source := billing.LegacyFinancialSource{
		Payments:         []billing.LegacyFinancialPayment{{ID: "1", Amount: "100"}, {ID: "2", Amount: "100"}, {ID: "3", Amount: "200"}},
		WaitlistPayments: []billing.LegacyFinancialPayment{{ID: waitlistID, Amount: "40"}},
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
	if coverage.total != 4 || coverage.evidenceReviewed != 2 || coverage.samePaymentAliases != 1 || coverage.duplicateHeld != 1 || coverage.planHeld != 1 || coverage.writeHeld != 0 || coverage.proposed != 1 || coverage.studentAmount != 400 || coverage.waitlistAmount != 40 || coverage.sourceAmount != 440 || coverage.aliasAmount != 100 || coverage.economicAmount != 340 || coverage.duplicateHeldAmount != 200 || coverage.planHeldAmount != 40 || coverage.proposedAmount != 100 {
		t.Fatalf("unexpected payment coverage: %+v", coverage)
	}
}

func TestSummarizeFinancialPaymentCoverageRejectsUnaccountedRows(t *testing.T) {
	source := billing.LegacyFinancialSource{Payments: []billing.LegacyFinancialPayment{{ID: "1", Amount: "1"}}}
	intent := VerifiedFinancialWriteIntent{}
	if _, err := summarizeFinancialPaymentCoverage(source, intent, nil); err == nil {
		t.Fatal("expected uncovered source row to fail")
	}
}

func TestAddFinancialCoverageAmountRejectsOverflow(t *testing.T) {
	total := int64(math.MaxInt64)
	if addFinancialCoverageAmount(&total, 1) || total != math.MaxInt64 {
		t.Fatalf("overflow changed total: %d", total)
	}
}
