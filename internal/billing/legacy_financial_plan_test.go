package billing

import (
	"testing"
	"time"
)

func TestLegacyFinancialPlan(t *testing.T) {
	cutover := time.Now().UTC().Add(-time.Hour)
	fixture := func() (LegacyFinancialSource, []LegacyPaymentEvidence, []LegacyTuitionDecision, []LegacyObligationProposal, []LegacyAllocationProposal) {
		s := legacyFinancialFixture(cutover)
		e := paymentEvidenceFixture(s, cutover)
		due, price := int64(200), int64(200)
		t := []LegacyTuitionDecision{{SourceID: s.Students[0].ID, Disposition: "candidate", UserID: "subject", CourseID: "course", TuitionAmountMinor: &due, CatalogueAmountMinor: &price, Currency: CurrencyNGN, PriceBasis: "catalogue", EvidenceRef: "finance/tuition"}}
		o := []LegacyObligationProposal{{SourceStudentID: s.Students[0].ID, AmountDueMinor: 200, Currency: CurrencyNGN, CreatedAt: cutover.Add(-2 * time.Hour), EvidenceRef: "finance/obligation"}}
		a := []LegacyAllocationProposal{{SourceTable: "payment_history", SourceID: s.Payments[0].ID, Disposition: "allocate", SourceStudentID: s.Students[0].ID, EvidenceRef: "finance/allocation"}, {SourceTable: "waitlist_transactions", SourceID: s.WaitlistPayments[0].ID, Disposition: "hold", HoldReason: "destination_unresolved", EvidenceRef: "finance/held"}}
		return s, e, t, o, a
	}
	s, e, tuit, o, a := fixture()
	r, err := ValidateLegacyFinancialPlan(s, e, tuit, o, a, cutover)
	if err != nil || r.Obligations != 1 || r.Partial != 1 || r.AllocatedPayments != 1 || r.HeldPayments != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	for name, change := range map[string]func(*LegacyFinancialSource, *[]LegacyPaymentEvidence, *[]LegacyTuitionDecision, *[]LegacyObligationProposal, *[]LegacyAllocationProposal){
		"missing obligation": func(_ *LegacyFinancialSource, _ *[]LegacyPaymentEvidence, _ *[]LegacyTuitionDecision, o *[]LegacyObligationProposal, _ *[]LegacyAllocationProposal) {
			*o = nil
		},
		"wrong price": func(_ *LegacyFinancialSource, _ *[]LegacyPaymentEvidence, _ *[]LegacyTuitionDecision, o *[]LegacyObligationProposal, _ *[]LegacyAllocationProposal) {
			(*o)[0].AmountDueMinor++
		},
		"creation after payment": func(_ *LegacyFinancialSource, _ *[]LegacyPaymentEvidence, _ *[]LegacyTuitionDecision, o *[]LegacyObligationProposal, _ *[]LegacyAllocationProposal) {
			(*o)[0].CreatedAt = cutover
		},
		"missing allocation": func(_ *LegacyFinancialSource, _ *[]LegacyPaymentEvidence, _ *[]LegacyTuitionDecision, _ *[]LegacyObligationProposal, a *[]LegacyAllocationProposal) {
			*a = (*a)[:1]
		},
		"duplicate allocation": func(_ *LegacyFinancialSource, _ *[]LegacyPaymentEvidence, _ *[]LegacyTuitionDecision, _ *[]LegacyObligationProposal, a *[]LegacyAllocationProposal) {
			(*a)[1] = (*a)[0]
		},
		"wrong owner": func(s *LegacyFinancialSource, _ *[]LegacyPaymentEvidence, _ *[]LegacyTuitionDecision, _ *[]LegacyObligationProposal, a *[]LegacyAllocationProposal) {
			(*a)[0].SourceStudentID = s.Waitlist[0].ID
		},
		"held candidate payment": func(_ *LegacyFinancialSource, _ *[]LegacyPaymentEvidence, _ *[]LegacyTuitionDecision, _ *[]LegacyObligationProposal, a *[]LegacyAllocationProposal) {
			(*a)[0].Disposition = "hold"
			(*a)[0].SourceStudentID = ""
			(*a)[0].HoldReason = "financial_review_pending"
		},
		"wrong payer deposit": func(s *LegacyFinancialSource, _ *[]LegacyPaymentEvidence, _ *[]LegacyTuitionDecision, _ *[]LegacyObligationProposal, a *[]LegacyAllocationProposal) {
			(*a)[1].Disposition = "allocate"
			(*a)[1].HoldReason = ""
			(*a)[1].SourceStudentID = s.Students[0].ID
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, e, tuit, o, a := fixture()
			change(&s, &e, &tuit, &o, &a)
			if _, err := ValidateLegacyFinancialPlan(s, e, tuit, o, a, cutover); err != ErrLegacyFinancialPlan {
				t.Fatal("invalid plan accepted", err)
			}
		})
	}
	s, e, tuit, o, a = fixture()
	s.Waitlist[0].EmailKey = s.Students[0].EmailKey
	e[1].PayerEmailKey = s.Students[0].EmailKey
	a[1].Disposition = "allocate"
	a[1].HoldReason = ""
	a[1].SourceStudentID = s.Students[0].ID
	if r, err := ValidateLegacyFinancialPlan(s, e, tuit, o, a, cutover); err != nil || r.AllocatedPayments != 2 || r.HeldPayments != 0 {
		t.Fatalf("approved deposit %+v %v", r, err)
	}
	s.WaitlistPayments[0].Amount = "101"
	s.Waitlist[0].TotalPaid = "101"
	e[1].AmountMinor = 101
	if _, err := ValidateLegacyFinancialPlan(s, e, tuit, o, a, cutover); err != ErrLegacyFinancialPlan {
		t.Fatal("overpayment accepted")
	}
}
