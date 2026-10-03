package billing

import (
	"encoding/json"
	"testing"
	"time"
)

func TestLegacyInstallmentReview(t *testing.T) {
	cut := time.Now().UTC().Add(-time.Hour)
	s := legacyFinancialFixture(cut)
	e := paymentEvidenceFixture(s, cut)
	id := s.Students[0].ID
	due, price := int64(200), int64(200)
	tu := []LegacyTuitionDecision{{SourceID: id, Disposition: "candidate", UserID: "subject", CourseID: "course", TuitionAmountMinor: &due, CatalogueAmountMinor: &price, Currency: CurrencyNGN, PriceBasis: "catalogue", EvidenceRef: "finance/tuition"}}
	o := []LegacyObligationProposal{{SourceStudentID: id, AmountDueMinor: 200, Currency: CurrencyNGN, CreatedAt: cut.AddDate(0, 0, -90), EvidenceRef: "finance/obligation"}}
	a := []LegacyAllocationProposal{{SourceTable: "payment_history", SourceID: s.Payments[0].ID, Disposition: "allocate", SourceStudentID: id, EvidenceRef: "finance/allocation"}, {SourceTable: "waitlist_transactions", SourceID: s.WaitlistPayments[0].ID, Disposition: "hold", HoldReason: "destination_unresolved", EvidenceRef: "finance/hold"}}
	at := e[0].SettledAt
	future := at.AddDate(0, 0, 30)
	d := LegacyInstallmentDecision{SourceStudentID: id, Disposition: "installments", EvidenceRef: "finance/terms", Plan: &LegacyInstallmentSchedule{InitialAmountMinor: 100, IntervalDays: 30, GraceDays: 3, CohortStartsAt: at, ActivatedAt: &at, Installments: []LegacyInstallmentRow{{Sequence: 1, AmountDueMinor: 100, DueAt: &at, PaidAt: &at}, {Sequence: 2, AmountDueMinor: 100, DueAt: &future}}}}
	validate := func(d LegacyInstallmentDecision) (LegacyInstallmentCounts, error) {
		return ValidateLegacyInstallments(s, e, tu, o, a, []LegacyInstallmentDecision{d}, cut)
	}
	if r, err := validate(d); err != nil || r.Active != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	base, _ := json.Marshal(d)
	for name, change := range map[string]func(*LegacyInstallmentDecision){
		"missing plan":        func(d *LegacyInstallmentDecision) { d.Plan = nil },
		"duplicate sequence":  func(d *LegacyInstallmentDecision) { d.Plan.Installments[1].Sequence = 1 },
		"missing amount":      func(d *LegacyInstallmentDecision) { d.Plan.Installments[1].AmountDueMinor = 0 },
		"wrong total":         func(d *LegacyInstallmentDecision) { d.Plan.Installments[1].AmountDueMinor++ },
		"wrong activation":    func(d *LegacyInstallmentDecision) { d.Plan.ActivatedAt = nil },
		"invented completion": func(d *LegacyInstallmentDecision) { d.Plan.CompletedAt = &at },
		"changed due":         func(d *LegacyInstallmentDecision) { d.Plan.Installments[1].DueAt = &at },
		"unsettled paid":      func(d *LegacyInstallmentDecision) { d.Plan.Installments[1].PaidAt = &at },
		"wrong paid time":     func(d *LegacyInstallmentDecision) { d.Plan.Installments[0].PaidAt = &future },
		"spurious lock": func(d *LegacyInstallmentDecision) {
			d.Plan.Lock = &LegacyInstallmentLock{Sequence: 2, LockedAt: at, EvidenceRef: "finance/lock"}
		},
		"partial full payment": func(d *LegacyInstallmentDecision) { d.Disposition = "full_payment"; d.Plan = nil },
		"held with plan":       func(d *LegacyInstallmentDecision) { d.Disposition = "hold"; d.HoldReason = "schedule_evidence_missing" },
		"invalid terms":        func(d *LegacyInstallmentDecision) { d.Plan.IntervalDays = 1 },
	} {
		t.Run(name, func(t *testing.T) {
			var bad LegacyInstallmentDecision
			_ = json.Unmarshal(base, &bad)
			change(&bad)
			if _, err := validate(bad); err != ErrLegacyInstallmentReview {
				t.Fatal("bad schedule accepted", err)
			}
		})
	}
	d.Disposition = "hold"
	d.Plan = nil
	d.HoldReason = "schedule_evidence_missing"
	if r, err := validate(d); err != nil || r.Held != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	d = LegacyInstallmentDecision{}
	_ = json.Unmarshal(base, &d)
	d.Plan.InitialAmountMinor = 150
	d.Plan.ActivatedAt = nil
	d.Plan.Installments = []LegacyInstallmentRow{{Sequence: 1, AmountDueMinor: 150}, {Sequence: 2, AmountDueMinor: 50}}
	if r, err := validate(d); err != nil || r.Pending != 1 {
		t.Fatalf("pending %+v %v", r, err)
	}
	d = LegacyInstallmentDecision{}
	_ = json.Unmarshal(base, &d)
	s.Payments[0].Amount = "200"
	s.Bills[0].TotalPaid = "200"
	s.Bills[0].Status = "paid_in_full"
	e[0].AmountMinor = 200
	d.Plan.CompletedAt = &at
	d.Plan.Installments[1].PaidAt = &at
	if r, err := validate(d); err != nil || r.Paid != 1 {
		t.Fatalf("paid %+v %v", r, err)
	}
	d.Disposition = "full_payment"
	d.Plan = nil
	if r, err := validate(d); err != nil || r.FullPayment != 1 {
		t.Fatalf("full %+v %v", r, err)
	}
	s.Payments[0].Amount = "100"
	s.Bills[0].TotalPaid = "100"
	s.Bills[0].Status = "good_standing"
	e[0].AmountMinor = 100
	d = LegacyInstallmentDecision{}
	_ = json.Unmarshal(base, &d)
	// Historical activation, an overdue concrete installment and active lock.
	old := cut.AddDate(0, 0, -60)
	next := old.AddDate(0, 0, 30)
	overdue := next.AddDate(0, 0, 4)
	e[0].SettledAt = old
	s.Payments[0].CreatedAt = old.Format(time.RFC3339Nano)
	s.Bills[0].Status = "payment_locked"
	d.Plan.CohortStartsAt = old
	d.Plan.ActivatedAt = &old
	d.Plan.Installments[0].DueAt = &old
	d.Plan.Installments[0].PaidAt = &old
	d.Plan.Installments[1].DueAt = &next
	d.Plan.Installments[1].OverdueAt = &overdue
	d.Plan.Lock = &LegacyInstallmentLock{Sequence: 2, LockedAt: overdue, EvidenceRef: "finance/lock"}
	if r, err := validate(d); err != nil || r.Locks != 1 || r.Overdue != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	base, _ = json.Marshal(d)
	for name, change := range map[string]func(*LegacyInstallmentDecision){
		"missing lock":           func(d *LegacyInstallmentDecision) { d.Plan.Lock = nil },
		"wrong installment lock": func(d *LegacyInstallmentDecision) { d.Plan.Lock.Sequence = 1 },
		"premature lock":         func(d *LegacyInstallmentDecision) { d.Plan.Lock.LockedAt = next },
		"future lock":            func(d *LegacyInstallmentDecision) { d.Plan.Lock.LockedAt = cut.Add(time.Second) },
		"missing overdue":        func(d *LegacyInstallmentDecision) { d.Plan.Installments[1].OverdueAt = nil },
		"grace boundary": func(d *LegacyInstallmentDecision) {
			at := next.AddDate(0, 0, 3)
			d.Plan.Installments[1].OverdueAt = &at
		},
		"future overdue": func(d *LegacyInstallmentDecision) { at := cut.Add(time.Second); d.Plan.Installments[1].OverdueAt = &at },
	} {
		t.Run(name, func(t *testing.T) {
			var bad LegacyInstallmentDecision
			_ = json.Unmarshal(base, &bad)
			change(&bad)
			if _, err := validate(bad); err != ErrLegacyInstallmentReview {
				t.Fatal("bad lock accepted", err)
			}
		})
	}
	s.Bills[0].Status = "good_standing"
	if _, err := validate(d); err != ErrLegacyInstallmentReview {
		t.Fatal("source lock drift accepted")
	}
}
