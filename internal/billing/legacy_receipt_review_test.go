package billing

import (
	"encoding/json"
	"testing"
	"time"
)

func TestLegacyReceiptReview(t *testing.T) {
	cut := time.Now().UTC().Add(-time.Hour)
	reviewed := cut.Add(time.Minute)
	s := legacyFinancialFixture(cut)
	e := paymentEvidenceFixture(s, cut)
	a := []LegacyAllocationProposal{{SourceTable: e[0].SourceTable, SourceID: e[0].SourceID, Disposition: "allocate"}, {SourceTable: e[1].SourceTable, SourceID: e[1].SourceID, Disposition: "hold"}}
	at := e[0].SettledAt
	d := []LegacyReceiptDecision{{SourceTable: e[0].SourceTable, SourceID: e[0].SourceID, Disposition: "historical", Number: "KYBERN-HIST-001", AmountMinor: e[0].AmountMinor, Currency: CurrencyNGN, IssuedAt: &at, EvidenceRef: "finance/receipt"}, {SourceTable: e[1].SourceTable, SourceID: e[1].SourceID, Disposition: "hold", HoldReason: "payment_allocation_held", EvidenceRef: "finance/held"}}
	check := func(d []LegacyReceiptDecision) (LegacyReceiptCounts, error) {
		return ValidateLegacyReceipts("legacy", e, a, d, cut, reviewed)
	}
	if r, err := check(d); err != nil || r.Historical != 1 || r.Held != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	base, _ := json.Marshal(d)
	for name, change := range map[string]func(*[]LegacyReceiptDecision){
		"missing":                func(d *[]LegacyReceiptDecision) { *d = (*d)[:1] },
		"duplicate":              func(d *[]LegacyReceiptDecision) { (*d)[1] = (*d)[0] },
		"wrong amount":           func(d *[]LegacyReceiptDecision) { (*d)[0].AmountMinor++ },
		"wrong currency":         func(d *[]LegacyReceiptDecision) { (*d)[0].Currency = "USD" },
		"missing issued":         func(d *[]LegacyReceiptDecision) { (*d)[0].IssuedAt = nil },
		"before settlement":      func(d *[]LegacyReceiptDecision) { at := at.Add(-time.Second); (*d)[0].IssuedAt = &at },
		"future":                 func(d *[]LegacyReceiptDecision) { at := reviewed.Add(time.Second); (*d)[0].IssuedAt = &at },
		"post cutoff historical": func(d *[]LegacyReceiptDecision) { (*d)[0].IssuedAt = &reviewed },
		"bad number":             func(d *[]LegacyReceiptDecision) { (*d)[0].Number = "bad number" },
		"unapproved reissue":     func(d *[]LegacyReceiptDecision) { (*d)[0].Disposition = "reissue"; (*d)[0].IssuedAt = &reviewed },
		"backdated reissue": func(d *[]LegacyReceiptDecision) {
			(*d)[0].Disposition = "reissue"
			(*d)[0].Number = LegacyReissueReceiptNumber("legacy", e[0])
		},
		"hold with payload": func(d *[]LegacyReceiptDecision) {
			(*d)[0].Disposition = "hold"
			(*d)[0].HoldReason = "receipt_evidence_missing"
		},
		"held payment issued": func(d *[]LegacyReceiptDecision) {
			(*d)[1].Disposition = "historical"
			(*d)[1].Number = "KYBERN-HIST-002"
			(*d)[1].AmountMinor = e[1].AmountMinor
			(*d)[1].Currency = CurrencyNGN
			(*d)[1].IssuedAt = &at
			(*d)[1].HoldReason = ""
		},
	} {
		t.Run(name, func(t *testing.T) {
			var bad []LegacyReceiptDecision
			_ = json.Unmarshal(base, &bad)
			change(&bad)
			if _, err := check(bad); err != ErrLegacyReceiptReview {
				t.Fatal("bad receipt accepted", err)
			}
		})
	}
	d[0].Disposition = "reissue"
	d[0].Number = LegacyReissueReceiptNumber("legacy", e[0])
	d[0].IssuedAt = nil
	if r, err := check(d); err != nil || r.Reissues != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	if d[0].Number == LegacyReissueReceiptNumber("other", e[0]) {
		t.Fatal("source not bound")
	}
	d[0] = LegacyReceiptDecision{SourceTable: e[0].SourceTable, SourceID: e[0].SourceID, Disposition: "hold", HoldReason: "receipt_reissue_review_required", EvidenceRef: "finance/held"}
	if r, err := check(d); err != nil || r.Held != 2 {
		t.Fatalf("%+v %v", r, err)
	}
	// Duplicate receipt numbers are rejected even for different valid payments.
	a[1].Disposition = "allocate"
	for i := range d {
		at := e[i].SettledAt
		d[i] = LegacyReceiptDecision{SourceTable: e[i].SourceTable, SourceID: e[i].SourceID, Disposition: "historical", Number: "KYBERN-DUPLICATE", AmountMinor: e[i].AmountMinor, Currency: CurrencyNGN, IssuedAt: &at, EvidenceRef: "finance/receipt"}
	}
	if _, err := check(d); err != ErrLegacyReceiptReview {
		t.Fatal("duplicate number accepted")
	}
}
