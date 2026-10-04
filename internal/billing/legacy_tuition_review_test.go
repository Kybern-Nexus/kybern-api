package billing

import (
	"testing"
	"time"
)

func TestLegacyTuitionReview(t *testing.T) {
	cutoff := time.Now().UTC().Add(-time.Hour)
	fixture := func() (LegacyFinancialSource, []LegacyTuitionDecision) {
		s := legacyFinancialFixture(cutoff)
		due, price := int64(200), int64(200)
		return s, []LegacyTuitionDecision{{SourceID: s.Students[0].ID, Disposition: "candidate", UserID: "subject", CourseID: "course", TuitionAmountMinor: &due, CatalogueAmountMinor: &price, Currency: CurrencyNGN, PriceBasis: "catalogue", EvidenceRef: "finance/tuition-1"}}
	}
	s, d := fixture()
	if r, e := ValidateLegacyTuition(s, d, cutoff); e != nil || r.Candidates != 1 || r.OutstandingBalances != 1 {
		t.Fatalf("%+v %v", r, e)
	}
	*d[0].CatalogueAmountMinor = 300
	d[0].PriceBasis = "historical"
	d[0].HistoricalPriceEvidenceRef = "finance/original-contract"
	if r, e := ValidateLegacyTuition(s, d, cutoff); e != nil || r.HistoricalPrices != 1 {
		t.Fatalf("historical %+v %v", r, e)
	}
	for name, change := range map[string]func(*LegacyFinancialSource, *[]LegacyTuitionDecision){
		"missing":           func(_ *LegacyFinancialSource, d *[]LegacyTuitionDecision) { *d = nil },
		"duplicate":         func(_ *LegacyFinancialSource, d *[]LegacyTuitionDecision) { *d = append(*d, (*d)[0]) },
		"repricing":         func(_ *LegacyFinancialSource, d *[]LegacyTuitionDecision) { *(*d)[0].TuitionAmountMinor = 201 },
		"missing total":     func(_ *LegacyFinancialSource, d *[]LegacyTuitionDecision) { (*d)[0].TuitionAmountMinor = nil },
		"negative price":    func(_ *LegacyFinancialSource, d *[]LegacyTuitionDecision) { *(*d)[0].CatalogueAmountMinor = -1 },
		"currency":          func(_ *LegacyFinancialSource, d *[]LegacyTuitionDecision) { (*d)[0].Currency = "USD" },
		"unsupported basis": func(_ *LegacyFinancialSource, d *[]LegacyTuitionDecision) { (*d)[0].PriceBasis = "discount" },
		"historical without proof": func(_ *LegacyFinancialSource, d *[]LegacyTuitionDecision) {
			*(*d)[0].CatalogueAmountMinor = 300
			(*d)[0].PriceBasis = "historical"
		},
		"mismatch without history": func(_ *LegacyFinancialSource, d *[]LegacyTuitionDecision) { *(*d)[0].CatalogueAmountMinor = 300 },
		"source drift":             func(s *LegacyFinancialSource, _ *[]LegacyTuitionDecision) { s.Bills[0].TotalPaid = "99" },
		"invalid hold": func(_ *LegacyFinancialSource, d *[]LegacyTuitionDecision) {
			(*d)[0].Disposition = "hold"
			(*d)[0].HoldReason = "unknown"
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, d := fixture()
			change(&s, &d)
			if r, e := ValidateLegacyTuition(s, d, cutoff); e != ErrLegacyTuitionReview || r != (LegacyTuitionCounts{}) {
				t.Fatalf("accepted %+v %v", r, e)
			}
		})
	}
	s, d = fixture()
	d[0] = LegacyTuitionDecision{SourceID: s.Students[0].ID, Disposition: "hold", HoldReason: "historical_price_unresolved", EvidenceRef: "finance/held"}
	if r, e := ValidateLegacyTuition(s, d, cutoff); e != nil || r.Held != 1 || r.Candidates != 0 {
		t.Fatalf("hold %+v %v", r, e)
	}
	s, d = fixture()
	s.Payments[0].Gateway = "manual"
	s.Bills[0].Status = "payment_locked"
	if _, e := ValidateLegacyTuition(s, d, cutoff); e != nil {
		t.Fatal(e)
	}
}
