package billing

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func paymentEvidenceFixture(s LegacyFinancialSource, cutover time.Time) []LegacyPaymentEvidence {
	return []LegacyPaymentEvidence{
		{SourceTable: "payment_history", SourceID: s.Payments[0].ID, Kind: "paystack", Reference: s.Payments[0].Reference, AmountMinor: 100, Currency: CurrencyNGN, PayerEmailKey: s.Students[0].EmailKey, SettledAt: cutover.Add(-time.Hour), Status: "success", ProviderTransactionID: "provider-1", EvidenceRef: "finance/export-1"},
		{SourceTable: "waitlist_transactions", SourceID: s.WaitlistPayments[0].ID, Kind: "paystack", Reference: s.WaitlistPayments[0].Reference, AmountMinor: 40, Currency: CurrencyNGN, PayerEmailKey: s.Waitlist[0].EmailKey, SettledAt: cutover.Add(-time.Hour), Status: "success", ProviderTransactionID: "provider-2", EvidenceRef: "finance/export-1"},
	}
}

func TestLegacyPaymentEvidence(t *testing.T) {
	cutover := time.Now().UTC().Add(-time.Hour)
	s := legacyFinancialFixture(cutover)
	evidence := paymentEvidenceFixture(s, cutover)
	if r, e := ValidateLegacyPaymentEvidence(s, evidence, cutover); e != nil || r.PaystackPayments != 2 || r.ManualPayments != 0 || r.FeesUnknown != 2 || r.FeesReviewed != 0 {
		t.Fatalf("counts=%+v error=%v", r, e)
	}
	for name, change := range map[string]func(*LegacyFinancialSource, *[]LegacyPaymentEvidence){
		"amount":   func(_ *LegacyFinancialSource, e *[]LegacyPaymentEvidence) { (*e)[0].AmountMinor++ },
		"currency": func(_ *LegacyFinancialSource, e *[]LegacyPaymentEvidence) { (*e)[0].Currency = "USD" },
		"payer": func(_ *LegacyFinancialSource, e *[]LegacyPaymentEvidence) {
			(*e)[0].PayerEmailKey = "other@example.test"
		},
		"reference":    func(_ *LegacyFinancialSource, e *[]LegacyPaymentEvidence) { (*e)[0].Reference = "other-ref" },
		"source table": func(_ *LegacyFinancialSource, e *[]LegacyPaymentEvidence) { (*e)[0].SourceTable = "students" },
		"source id":    func(_ *LegacyFinancialSource, e *[]LegacyPaymentEvidence) { (*e)[0].SourceID = "2" },
		"duplicate":    func(_ *LegacyFinancialSource, e *[]LegacyPaymentEvidence) { (*e)[1] = (*e)[0] },
		"missing":      func(_ *LegacyFinancialSource, e *[]LegacyPaymentEvidence) { *e = (*e)[:1] },
		"extra":        func(_ *LegacyFinancialSource, e *[]LegacyPaymentEvidence) { *e = append(*e, (*e)[0]) },
		"provider duplicate": func(_ *LegacyFinancialSource, e *[]LegacyPaymentEvidence) {
			(*e)[1].ProviderTransactionID = (*e)[0].ProviderTransactionID
		},
		"provider missing": func(_ *LegacyFinancialSource, e *[]LegacyPaymentEvidence) { (*e)[0].ProviderTransactionID = "" },
		"provider invalid": func(_ *LegacyFinancialSource, e *[]LegacyPaymentEvidence) { (*e)[0].ProviderTransactionID = "bad\nref" },
		"failed":           func(_ *LegacyFinancialSource, e *[]LegacyPaymentEvidence) { (*e)[0].Status = "failed" },
		"future": func(_ *LegacyFinancialSource, e *[]LegacyPaymentEvidence) {
			(*e)[0].SettledAt = cutover.Add(time.Second)
		},
		"missing time":       func(_ *LegacyFinancialSource, e *[]LegacyPaymentEvidence) { (*e)[0].SettledAt = time.Time{} },
		"missing audit":      func(_ *LegacyFinancialSource, e *[]LegacyPaymentEvidence) { (*e)[0].EvidenceRef = "" },
		"source discrepancy": func(s *LegacyFinancialSource, _ *[]LegacyPaymentEvidence) { s.Bills[0].TotalPaid = "99" },
		"manual unapproved": func(s *LegacyFinancialSource, e *[]LegacyPaymentEvidence) {
			s.Payments[0].Gateway = "manual"
			(*e)[0].Kind = "manual"
			(*e)[0].Status = "pending"
			(*e)[0].ProviderTransactionID = ""
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := legacyFinancialFixture(cutover)
			e := paymentEvidenceFixture(s, cutover)
			change(&s, &e)
			if r, err := ValidateLegacyPaymentEvidence(s, e, cutover); err != ErrLegacyPaymentEvidence || r != (LegacyPaymentEvidenceCounts{}) {
				t.Fatalf("accepted evidence: %+v %v", r, err)
			}
		})
	}
	s.Payments[0].Gateway = "manual"
	evidence[0].Kind = "manual"
	evidence[0].Status = "approved"
	evidence[0].ProviderTransactionID = ""
	s.Bills[0].Status = "payment_locked"
	if r, e := ValidateLegacyPaymentEvidence(s, evidence, cutover); e != nil || r.PaystackPayments != 1 || r.ManualPayments != 1 {
		t.Fatalf("manual evidence=%+v %v", r, e)
	}
	if strings.Contains(fmt.Sprintf("%+v", evidence), s.Students[0].EmailKey) {
		t.Fatal("private evidence formatting exposed payer")
	}
}

func TestLegacyPaymentEvidenceExcludesReviewedAliasWithoutMutatingSource(t *testing.T) {
	cutover := time.Now().UTC().Add(-time.Hour)
	source := legacyFinancialFixture(cutover)
	source.Applications = nil
	source.Payments = append(source.Payments, LegacyFinancialPayment{ID: "2", PartyID: source.Payments[0].PartyID, Amount: "100", Reference: source.Payments[0].Reference, Gateway: "paystack", CreatedAt: source.Payments[0].CreatedAt})
	evidence := paymentEvidenceFixture(source, cutover)
	excluded := map[string]bool{"payment_history:2": true}
	if _, err := ValidateLegacyPaymentEvidence(source, evidence, cutover); err != ErrLegacyPaymentEvidence {
		t.Fatal("unsigned duplicate alias was accepted")
	}
	counts, err := ValidateLegacyPaymentEvidenceWithReferenceReview(source, evidence, cutover, excluded, nil)
	if err != nil || counts.PaystackPayments != 2 || len(source.Payments) != 2 {
		t.Fatalf("reviewed alias validation=%+v err=%v sourceRows=%d", counts, err, len(source.Payments))
	}
}

func TestLegacyPaymentFeeEvidence(t *testing.T) {
	cutover := time.Now().UTC().Add(-time.Hour)
	s := legacyFinancialFixture(cutover)
	for _, fee := range []int64{0, 7, 100} {
		e := paymentEvidenceFixture(s, cutover)
		e[0].FeeMinor, e[0].FeeEvidenceRef = &fee, "finance/reviewed-fee"
		got, err := ValidateLegacyPaymentEvidence(s, e, cutover)
		if err != nil || got.FeesReviewed != 1 || got.FeesUnknown != 1 {
			t.Fatal("explicit fee rejected", err)
		}
		if e[0].AmountMinor != 100 {
			t.Fatal("fee subtracted from student collection")
		}
	}
	for _, fee := range []int64{-1, 101} {
		e := paymentEvidenceFixture(s, cutover)
		e[0].FeeMinor, e[0].FeeEvidenceRef = &fee, "finance/reviewed-fee"
		if got, err := ValidateLegacyPaymentEvidence(s, e, cutover); err != ErrLegacyPaymentEvidence || got != (LegacyPaymentEvidenceCounts{}) {
			t.Fatal("invalid fee accepted")
		}
	}
	e := paymentEvidenceFixture(s, cutover)
	e[0].FeeEvidenceRef = "finance/reviewed-fee"
	if _, err := ValidateLegacyPaymentEvidence(s, e, cutover); err != ErrLegacyPaymentEvidence {
		t.Fatal("audit without fee accepted")
	}
	fee := int64(0)
	e[0].FeeMinor = &fee
	e[0].FeeEvidenceRef = ""
	if _, err := ValidateLegacyPaymentEvidence(s, e, cutover); err != ErrLegacyPaymentEvidence {
		t.Fatal("fee without audit accepted")
	}
}
