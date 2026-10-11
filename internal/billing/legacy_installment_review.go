package billing

import (
	"errors"
	"sort"
	"time"
)

var ErrLegacyInstallmentReview = errors.New("legacy installment evidence does not match the reviewed financial plan")

// These are historical proposals, not live plan creation requests. Evidence and
// lifecycle dates must be reviewed explicitly; none are written by this check.
type LegacyInstallmentDecision struct {
	SourceStudentID string                     `json:"source_student_id"`
	Disposition     string                     `json:"disposition"`
	HoldReason      string                     `json:"hold_reason,omitempty"`
	EvidenceRef     string                     `json:"evidence_ref"`
	Plan            *LegacyInstallmentSchedule `json:"plan,omitempty"`
}
type LegacyInstallmentSchedule struct {
	InitialAmountMinor int64                  `json:"initial_amount_minor"`
	IntervalDays       int                    `json:"interval_days"`
	GraceDays          int                    `json:"grace_days"`
	CohortStartsAt     time.Time              `json:"cohort_starts_at"`
	ActivatedAt        *time.Time             `json:"activated_at,omitempty"`
	CompletedAt        *time.Time             `json:"completed_at,omitempty"`
	Installments       []LegacyInstallmentRow `json:"installments"`
	Lock               *LegacyInstallmentLock `json:"lock,omitempty"`
}
type LegacyInstallmentRow struct {
	Sequence       int        `json:"sequence"`
	AmountDueMinor int64      `json:"amount_due_minor"`
	DueAt          *time.Time `json:"due_at,omitempty"`
	PaidAt         *time.Time `json:"paid_at,omitempty"`
	OverdueAt      *time.Time `json:"overdue_at,omitempty"`
}
type LegacyInstallmentLock struct {
	Sequence    int       `json:"sequence"`
	LockedAt    time.Time `json:"locked_at"`
	EvidenceRef string    `json:"evidence_ref"`
}
type LegacyInstallmentCounts struct{ FullPayment, Plans, Pending, Active, Paid, Overdue, Locks, Held int }

// ValidateLegacyInstallments repeats financial validation before using the
// cumulative settled ledger. Future due dates are permitted, future lifecycle
// evidence is not. The live worker's strict grace-boundary rule is preserved.
func ValidateLegacyInstallments(source LegacyFinancialSource, evidence []LegacyPaymentEvidence, tuition []LegacyTuitionDecision, obligations []LegacyObligationProposal, allocations []LegacyAllocationProposal, decisions []LegacyInstallmentDecision, cutoff time.Time) (LegacyInstallmentCounts, error) {
	return ValidateLegacyInstallmentsWithReferenceReview(source, evidence, tuition, obligations, allocations, decisions, cutoff, nil, nil)
}

func ValidateLegacyInstallmentsWithReferenceReview(source LegacyFinancialSource, evidence []LegacyPaymentEvidence, tuition []LegacyTuitionDecision, obligations []LegacyObligationProposal, allocations []LegacyAllocationProposal, decisions []LegacyInstallmentDecision, cutoff time.Time, excludedSourceRows, reviewedReferences map[string]bool) (LegacyInstallmentCounts, error) {
	fail := func() (LegacyInstallmentCounts, error) { return LegacyInstallmentCounts{}, ErrLegacyInstallmentReview }
	if _, err := ValidateLegacyFinancialPlanWithReferenceReview(source, evidence, tuition, obligations, allocations, cutoff, excludedSourceRows, reviewedReferences); err != nil || len(decisions) != len(obligations) {
		return fail()
	}
	ob := map[string]LegacyObligationProposal{}
	bills := map[string]string{}
	for _, o := range obligations {
		ob[o.SourceStudentID] = o
	}
	for _, b := range source.Bills {
		bills[b.StudentID] = b.Status
	}
	byKey := map[string]LegacyPaymentEvidence{}
	for _, e := range evidence {
		byKey[e.SourceTable+":"+e.SourceID] = e
	}
	payments := map[string][]LegacyPaymentEvidence{}
	for _, a := range allocations {
		if a.Disposition == "allocate" {
			payments[a.SourceStudentID] = append(payments[a.SourceStudentID], byKey[a.SourceTable+":"+a.SourceID])
		}
	}
	r := LegacyInstallmentCounts{}
	for _, d := range decisions {
		o, ok := ob[d.SourceStudentID]
		if !ok || d.EvidenceRef == "" {
			return fail()
		}
		delete(ob, d.SourceStudentID)
		if d.Disposition == "hold" {
			if d.Plan != nil {
				return fail()
			}
			switch d.HoldReason {
			case "schedule_evidence_missing", "historical_terms_incompatible", "lock_evidence_missing":
			default:
				return fail()
			}
			r.Held++
			continue
		}
		if d.HoldReason != "" {
			return fail()
		}
		ledger := payments[d.SourceStudentID]
		sort.Slice(ledger, func(i, j int) bool { return ledger[i].SettledAt.Before(ledger[j].SettledAt) })
		var total int64
		for _, e := range ledger {
			total += e.AmountMinor
		} // bounded by validated obligation
		if d.Disposition == "full_payment" {
			if d.Plan != nil || bills[d.SourceStudentID] == "payment_locked" || (total != 0 && total != o.AmountDueMinor) {
				return fail()
			}
			r.FullPayment++
			continue
		}
		if d.Disposition != "installments" || d.Plan == nil {
			return fail()
		}
		p := d.Plan
		terms := InstallmentPlanTerms{InitialAmount: Money{MinorUnits: p.InitialAmountMinor, Currency: o.Currency}, Count: len(p.Installments), IntervalDays: p.IntervalDays, GraceDays: p.GraceDays, CohortStartsAt: p.CohortStartsAt}
		if terms.Validate(Money{MinorUnits: o.AmountDueMinor, Currency: o.Currency}) != nil {
			return fail()
		}
		// Equal-timestamp receipts form one cumulative threshold instant. No source
		// row order is used to invent a different activation or completion time.
		crossing := func(threshold int64) *time.Time {
			var sum int64
			for _, e := range ledger {
				sum += e.AmountMinor
				if sum >= threshold {
					at := e.SettledAt
					return &at
				}
			}
			return nil
		}
		activation := crossing(p.InitialAmountMinor)
		completion := crossing(o.AmountDueMinor)
		if !sameLegacyTime(p.ActivatedAt, activation) || !sameLegacyTime(p.CompletedAt, completion) {
			return fail()
		}
		r.Plans++
		if activation == nil {
			r.Pending++
		} else if completion != nil {
			r.Paid++
		} else {
			r.Active++
		}
		var cumulative int64
		unpaidOverdue := map[int]time.Time{}
		for i, row := range p.Installments {
			if row.Sequence != i+1 || row.AmountDueMinor <= 0 || row.AmountDueMinor > o.AmountDueMinor-cumulative || (i == 0 && row.AmountDueMinor != p.InitialAmountMinor) {
				return fail()
			}
			cumulative += row.AmountDueMinor
			if activation == nil {
				if row.DueAt != nil || row.PaidAt != nil || row.OverdueAt != nil {
					return fail()
				}
				continue
			}
			due := *activation
			if i > 0 {
				anchor := p.CohortStartsAt
				if activation.After(anchor) {
					anchor = *activation
				}
				due = anchor.AddDate(0, 0, p.IntervalDays*i)
			}
			paid := crossing(cumulative)
			if !sameLegacyTime(row.DueAt, &due) || !sameLegacyTime(row.PaidAt, paid) {
				return fail()
			}
			boundary := due.AddDate(0, 0, p.GraceDays)
			if row.OverdueAt != nil {
				at := *row.OverdueAt
				if at.IsZero() || !at.After(boundary) || at.After(cutoff) || paid != nil && at.After(*paid) {
					return fail()
				}
				if paid == nil {
					unpaidOverdue[row.Sequence] = at
					r.Overdue++
				}
			} else if paid == nil && boundary.Before(cutoff) {
				return fail()
			}
		}
		if cumulative != o.AmountDueMinor {
			return fail()
		}
		if len(unpaidOverdue) > 0 {
			if p.Lock == nil || bills[d.SourceStudentID] != "payment_locked" {
				return fail()
			}
			at, ok := unpaidOverdue[p.Lock.Sequence]
			if !ok || p.Lock.EvidenceRef == "" || p.Lock.LockedAt.Before(at) || p.Lock.LockedAt.After(cutoff) {
				return fail()
			}
			r.Locks++
		} else if p.Lock != nil || bills[d.SourceStudentID] == "payment_locked" {
			return fail()
		}
	}
	if len(ob) != 0 {
		return fail()
	}
	return r, nil
}

func sameLegacyTime(a, b *time.Time) bool {
	return a == nil && b == nil || a != nil && b != nil && a.Equal(*b)
}
