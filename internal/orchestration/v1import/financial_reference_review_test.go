package v1import

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
)

func referenceReviewFixture() (FinancialReferenceReview, FinancialReferenceSourceRow, FinancialReferenceSourceRow) {
	now := time.Now().UTC()
	c := FinancialReferenceReview{Config: validConfig(), ReviewedAt: now.Add(-time.Minute)}
	c.Scope = FinancialReferenceScope
	c.CutoverAt = now.Add(-time.Hour)
	c.SourceRows = 2
	first := FinancialReferenceSourceRow{SourceTable: "payment_history", SourceID: "1", EvidenceRef: "finance/provider-proof-1"}
	second := FinancialReferenceSourceRow{SourceTable: "waitlist_transactions", SourceID: uuid.NewString(), EvidenceRef: "finance/provider-proof-1"}
	digest := sha256.Sum256([]byte("private-provider-reference"))
	c.Groups = []FinancialReferenceGroupDecision{{ReferenceSHA256: hex.EncodeToString(digest[:]), Disposition: "same_payment", Canonical: &first, Members: []FinancialReferenceSourceRow{first, second}, EvidenceRef: "finance/provider-proof-1"}}
	return c, first, second
}

func TestFinancialReferenceReviewContract(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c, _, _ := referenceReviewFixture()
	verify := func(review FinancialReferenceReview) error {
		raw, err := json.Marshal(review)
		if err != nil {
			return err
		}
		_, err = VerifyFinancialReferenceReview(raw, ed25519.Sign(priv, raw), pub, time.Now())
		return err
	}
	if err := verify(c); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*FinancialReferenceReview){
		"wrong scope":             func(v *FinancialReferenceReview) { v.Scope = "all" },
		"expired":                 func(v *FinancialReferenceReview) { v.ExpiresAt = time.Now().Add(-time.Second) },
		"unsupported disposition": func(v *FinancialReferenceReview) { v.Groups[0].Disposition = "ignore" },
		"no canonical":            func(v *FinancialReferenceReview) { v.Groups[0].Canonical = nil },
		"canonical outside group": func(v *FinancialReferenceReview) {
			row := *v.Groups[0].Canonical
			row.SourceID = "2"
			v.Groups[0].Canonical = &row
		},
		"bad evidence reference": func(v *FinancialReferenceReview) { v.Groups[0].EvidenceRef = "private@example.test" },
		"duplicate member": func(v *FinancialReferenceReview) {
			v.Groups[0].Members = append(v.Groups[0].Members, v.Groups[0].Members[0])
		},
	} {
		t.Run(name, func(t *testing.T) {
			bad := c
			bad.Groups = append([]FinancialReferenceGroupDecision(nil), c.Groups...)
			bad.Groups[0].Members = append([]FinancialReferenceSourceRow(nil), c.Groups[0].Members...)
			change(&bad)
			if verify(bad) != ErrConfig {
				t.Fatal("invalid financial reference decision was accepted")
			}
		})
	}
	distinct := c
	distinct.Groups = append([]FinancialReferenceGroupDecision(nil), c.Groups...)
	distinct.Groups[0].Disposition = "distinct_payments"
	distinct.Groups[0].Canonical = nil
	distinct.Groups[0].Members = append([]FinancialReferenceSourceRow(nil), c.Groups[0].Members...)
	distinct.Groups[0].Members[1].EvidenceRef = "finance/provider-proof-2"
	if err := verify(distinct); err != nil {
		t.Fatalf("distinct payment disposition rejected: %v", err)
	}
	distinct.Groups[0].Members[1].EvidenceRef = distinct.Groups[0].Members[0].EvidenceRef
	if verify(distinct) != ErrConfig {
		t.Fatal("distinct records reused one evidence reference")
	}
}
