package v1import

import (
	"math"
	"testing"

	"github.com/Kybern-Nexus/kybern-api/internal/billing"
)

func TestFinancialFeeCoverageSeparatesReviewedHeldAndUnknown(t *testing.T) {
	fee, zero, full := int64(7), int64(0), int64(100)
	rows := []billing.LegacyPaymentEvidence{
		{SourceTable: "payment_history", SourceID: "1", AmountMinor: 100, Currency: billing.CurrencyNGN, FeeMinor: &fee},
		{SourceTable: "payment_history", SourceID: "2", AmountMinor: 100, Currency: billing.CurrencyNGN, FeeMinor: &zero},
		{SourceTable: "waitlist_transactions", SourceID: "3", AmountMinor: 100, Currency: billing.CurrencyNGN, FeeMinor: &full},
		{SourceTable: "payment_history", SourceID: "4", AmountMinor: 100, Currency: billing.CurrencyNGN},
	}
	allocations := []billing.LegacyAllocationProposal{
		{SourceTable: "payment_history", SourceID: "1", SourceStudentID: "student", Disposition: "allocate"},
		{SourceTable: "payment_history", SourceID: "2", Disposition: "hold"},
		{SourceTable: "waitlist_transactions", SourceID: "3", SourceStudentID: "held", Disposition: "allocate"},
		{SourceTable: "payment_history", SourceID: "4", SourceStudentID: "student", Disposition: "allocate"},
	}
	writes := []FinancialWriteDecision{{SourceStudentID: "student", Disposition: "propose_write"}, {SourceStudentID: "held", Disposition: "hold"}}
	c, err := summarizeFinancialFeeCoverage(rows, allocations, writes)
	if err != nil || c.reviewed != 3 || c.unknown != 1 || c.proposedUnknown != 1 || c.reviewedGross != 300 || c.reviewedFee != 107 || c.reviewedNet != 193 || c.proposedFee != 7 || c.proposedNet != 93 || c.planHeldFee != 0 || c.planHeldNet != 100 || c.writeHeldFee != 100 || c.writeHeldNet != 0 {
		t.Fatalf("incorrect fee partition: %+v, %v", c, err)
	}
	if c.reviewedGross != c.reviewedFee+c.reviewedNet || c.reviewedFee != c.proposedFee+c.planHeldFee+c.writeHeldFee || c.reviewedNet != c.proposedNet+c.planHeldNet+c.writeHeldNet {
		t.Fatal("fee and net amounts do not partition")
	}
}

func TestFinancialFeeCoverageRejectsInvalidOrUncoveredEvidence(t *testing.T) {
	for _, name := range []string{"negative", "over gross", "duplicate evidence", "duplicate allocation", "missing allocation", "extra allocation", "unknown disposition", "missing writer", "duplicate writer", "wrong currency", "overflow"} {
		t.Run(name, func(t *testing.T) {
			fee := int64(7)
			rows := []billing.LegacyPaymentEvidence{{SourceTable: "payment_history", SourceID: "1", AmountMinor: 100, Currency: billing.CurrencyNGN, FeeMinor: &fee}}
			allocations := []billing.LegacyAllocationProposal{{SourceTable: "payment_history", SourceID: "1", SourceStudentID: "student", Disposition: "allocate"}}
			writes := []FinancialWriteDecision{{SourceStudentID: "student", Disposition: "propose_write"}}
			switch name {
			case "negative":
				fee = -1
			case "over gross":
				fee = 101
			case "duplicate evidence":
				rows = append(rows, rows[0])
			case "duplicate allocation":
				allocations = append(allocations, allocations[0])
			case "missing allocation":
				allocations = nil
			case "extra allocation":
				allocations = append(allocations, billing.LegacyAllocationProposal{SourceTable: "payment_history", SourceID: "2", Disposition: "hold"})
			case "unknown disposition":
				allocations[0].Disposition = "ignore"
			case "missing writer":
				writes = nil
			case "duplicate writer":
				writes = append(writes, writes[0])
			case "wrong currency":
				rows[0].Currency = "USD"
			case "overflow":
				rows[0].AmountMinor = math.MaxInt64
				rows = append(rows, rows[0])
				rows[1].SourceID = "2"
				allocations = append(allocations, allocations[0])
				allocations[1].SourceID = "2"
			}
			if _, err := summarizeFinancialFeeCoverage(rows, allocations, writes); err != ErrSource {
				t.Fatalf("expected redacted source failure, got %v", err)
			}
		})
	}
}
