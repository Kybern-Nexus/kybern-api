package billing

import (
	"errors"
	"time"
)

var ErrLegacyFinancialPlan = errors.New("legacy financial plan does not match approved evidence")

type LegacyObligationProposal struct {
	SourceStudentID string    `json:"source_student_id"`
	AmountDueMinor  int64     `json:"amount_due_minor"`
	Currency        Currency  `json:"currency"`
	CreatedAt       time.Time `json:"created_at"`
	EvidenceRef     string    `json:"evidence_ref"`
}
type LegacyAllocationProposal struct {
	SourceTable     string `json:"source_table"`
	SourceID        string `json:"source_id"`
	Disposition     string `json:"disposition"`
	SourceStudentID string `json:"source_student_id,omitempty"`
	HoldReason      string `json:"hold_reason,omitempty"`
	EvidenceRef     string `json:"evidence_ref"`
}
type LegacyFinancialPlanCounts struct{ Obligations, AllocatedPayments, HeldPayments, Pending, Partial, Paid int }

// ValidateLegacyFinancialPlan accounts for whole settled transactions. It does
// not invent installments, create subjects or approve historical activation.
func ValidateLegacyFinancialPlan(source LegacyFinancialSource, payments []LegacyPaymentEvidence, tuition []LegacyTuitionDecision, obligations []LegacyObligationProposal, allocations []LegacyAllocationProposal, cutover time.Time) (LegacyFinancialPlanCounts, error) {
	return ValidateLegacyFinancialPlanWithReferenceReview(source, payments, tuition, obligations, allocations, cutover, nil, nil)
}

func ValidateLegacyFinancialPlanWithReferenceReview(source LegacyFinancialSource, payments []LegacyPaymentEvidence, tuition []LegacyTuitionDecision, obligations []LegacyObligationProposal, allocations []LegacyAllocationProposal, cutover time.Time, excludedSourceRows, reviewedReferences map[string]bool) (LegacyFinancialPlanCounts, error) {
	r := LegacyFinancialPlanCounts{}
	if _, e := ValidateLegacyPaymentEvidenceWithReferenceReview(source, payments, cutover, excludedSourceRows, reviewedReferences); e != nil {
		return r, ErrLegacyFinancialPlan
	}
	if _, e := ValidateLegacyTuitionWithReferenceReview(source, tuition, cutover, excludedSourceRows, reviewedReferences); e != nil {
		return r, ErrLegacyFinancialPlan
	}
	candidates := map[string]LegacyTuitionDecision{}
	for _, d := range tuition {
		if d.Disposition == "candidate" {
			candidates[d.SourceID] = d
		}
	}
	if len(obligations) != len(candidates) || len(allocations) != len(payments) {
		return r, ErrLegacyFinancialPlan
	}
	plans := map[string]LegacyObligationProposal{}
	allocated := map[string]int64{}
	for _, o := range obligations {
		d, ok := candidates[o.SourceStudentID]
		if !ok || plans[o.SourceStudentID].SourceStudentID != "" || o.AmountDueMinor != *d.TuitionAmountMinor || o.AmountDueMinor <= 0 || o.Currency != CurrencyNGN || o.CreatedAt.IsZero() || o.CreatedAt.After(cutover) || o.EvidenceRef == "" {
			return LegacyFinancialPlanCounts{}, ErrLegacyFinancialPlan
		}
		plans[o.SourceStudentID] = o
	}
	type ledger struct{ student, email string }
	ledgerOwners := map[string]ledger{}
	studentEmails, waitlistEmails := map[string]string{}, map[string]string{}
	for _, s := range source.Students {
		studentEmails[s.ID] = s.EmailKey
	}
	for _, w := range source.Waitlist {
		waitlistEmails[w.ID] = w.EmailKey
	}
	for _, p := range source.Payments {
		ledgerOwners["payment_history:"+p.ID] = ledger{p.PartyID, studentEmails[p.PartyID]}
	}
	for _, p := range source.WaitlistPayments {
		ledgerOwners["waitlist_transactions:"+p.ID] = ledger{"", waitlistEmails[p.PartyID]}
	}
	evidence := map[string]LegacyPaymentEvidence{}
	for _, e := range payments {
		evidence[e.SourceTable+":"+e.SourceID] = e
	}
	for _, a := range allocations {
		key := a.SourceTable + ":" + a.SourceID
		e, ok := evidence[key]
		owner := ledgerOwners[key]
		if !ok || a.EvidenceRef == "" {
			return LegacyFinancialPlanCounts{}, ErrLegacyFinancialPlan
		}
		delete(evidence, key)
		switch a.Disposition {
		case "hold":
			if a.SourceStudentID != "" {
				return LegacyFinancialPlanCounts{}, ErrLegacyFinancialPlan
			}
			// A reviewed student candidate must account for its own paid ledger; a hold
			// cannot quietly lower the imported balance or remove a student's payment.
			if owner.student != "" {
				if _, ok := candidates[owner.student]; ok {
					return LegacyFinancialPlanCounts{}, ErrLegacyFinancialPlan
				}
			}
			switch a.HoldReason {
			case "destination_unresolved", "duplicate_review_required", "financial_review_pending":
			default:
				return LegacyFinancialPlanCounts{}, ErrLegacyFinancialPlan
			}
			r.HeldPayments++
		case "allocate":
			o, ok := plans[a.SourceStudentID]
			if !ok || a.HoldReason != "" || owner.email != studentEmails[a.SourceStudentID] || owner.student != "" && owner.student != a.SourceStudentID || e.SettledAt.Before(o.CreatedAt) || e.AmountMinor > o.AmountDueMinor-allocated[a.SourceStudentID] {
				return LegacyFinancialPlanCounts{}, ErrLegacyFinancialPlan
			}
			allocated[a.SourceStudentID] += e.AmountMinor
			r.AllocatedPayments++
		default:
			return LegacyFinancialPlanCounts{}, ErrLegacyFinancialPlan
		}
	}
	for id, o := range plans {
		switch amount := allocated[id]; {
		case amount == 0:
			r.Pending++
		case amount == o.AmountDueMinor:
			r.Paid++
		default:
			r.Partial++
		}
	}
	if len(evidence) != 0 {
		return LegacyFinancialPlanCounts{}, ErrLegacyFinancialPlan
	}
	r.Obligations = len(plans)
	return r, nil
}
