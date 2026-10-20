package v1import

import "github.com/Kybern-Nexus/kybern-api/internal/billing"

// Fee totals cover selected signed evidence only. Unresolved duplicate rows
// have no selected evidence, and aliases must not be counted a second time.
type financialFeeCoverage struct {
	reviewed, unknown, proposedUnknown      int
	reviewedGross, reviewedFee, reviewedNet int64
	planHeldFee, planHeldNet                int64
	writeHeldFee, writeHeldNet              int64
	proposedFee, proposedNet                int64
}

func summarizeFinancialFeeCoverage(rows []billing.LegacyPaymentEvidence, allocations []billing.LegacyAllocationProposal, writes []FinancialWriteDecision) (financialFeeCoverage, error) {
	c := financialFeeCoverage{}
	byRow := make(map[string]billing.LegacyPaymentEvidence, len(rows))
	for _, row := range rows {
		key := row.SourceTable + ":" + row.SourceID
		if _, exists := byRow[key]; exists || row.SourceID == "" || (row.SourceTable != "payment_history" && row.SourceTable != "waitlist_transactions") || row.Currency != billing.CurrencyNGN || row.AmountMinor <= 0 {
			return financialFeeCoverage{}, ErrSource
		}
		byRow[key] = row
	}
	dispositions := make(map[string]string, len(writes))
	for _, write := range writes {
		if _, exists := dispositions[write.SourceStudentID]; exists || write.SourceStudentID == "" || (write.Disposition != "hold" && write.Disposition != "propose_write") {
			return financialFeeCoverage{}, ErrSource
		}
		dispositions[write.SourceStudentID] = write.Disposition
	}
	seen := make(map[string]bool, len(allocations))
	for _, allocation := range allocations {
		key := allocation.SourceTable + ":" + allocation.SourceID
		row, ok := byRow[key]
		if !ok || seen[key] {
			return financialFeeCoverage{}, ErrSource
		}
		seen[key] = true
		var feeTotal, netTotal *int64
		proposed := false
		switch allocation.Disposition {
		case "hold":
			feeTotal, netTotal = &c.planHeldFee, &c.planHeldNet
		case "allocate":
			switch dispositions[allocation.SourceStudentID] {
			case "hold":
				feeTotal, netTotal = &c.writeHeldFee, &c.writeHeldNet
			case "propose_write":
				feeTotal, netTotal, proposed = &c.proposedFee, &c.proposedNet, true
			default:
				return financialFeeCoverage{}, ErrSource
			}
		default:
			return financialFeeCoverage{}, ErrSource
		}
		if row.FeeMinor == nil {
			c.unknown++
			if proposed {
				c.proposedUnknown++
			}
			continue // Missing evidence is not a reviewed zero fee.
		}
		fee := *row.FeeMinor
		if fee < 0 || fee > row.AmountMinor {
			return financialFeeCoverage{}, ErrSource
		}
		net := row.AmountMinor - fee
		if !addFinancialCoverageAmount(&c.reviewedGross, row.AmountMinor) || !addFinancialCoverageAmount(&c.reviewedFee, fee) || !addFinancialCoverageAmount(&c.reviewedNet, net) || !addFinancialCoverageAmount(feeTotal, fee) || !addFinancialCoverageAmount(netTotal, net) {
			return financialFeeCoverage{}, ErrSource
		}
		c.reviewed++
	}
	if len(seen) != len(byRow) {
		return financialFeeCoverage{}, ErrSource
	}
	return c, nil
}
