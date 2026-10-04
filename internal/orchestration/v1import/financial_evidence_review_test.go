package v1import

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/billing"
)

func financialReviewFixture() (FinancialEvidenceReview, FinancialEvidenceDocument) {
	c := FinancialEvidenceReview{Config: validConfig(), ReviewedAt: time.Now().UTC().Add(-time.Minute)}
	c.Scope = FinancialEvidenceScope
	c.CutoverAt = time.Now().UTC().Add(-time.Hour)
	c.SourceRows = 1
	d := FinancialEvidenceDocument{Version: 1, Scope: "normalized_legacy_payment_evidence", Rows: []billing.LegacyPaymentEvidence{{SourceTable: "payment_history", SourceID: "1", Kind: "paystack", Reference: "private-ref", AmountMinor: 100, Currency: billing.CurrencyNGN, PayerEmailKey: "student@example.test", SettledAt: c.CutoverAt.Add(-time.Minute), Status: "success", ProviderTransactionID: "provider-1", EvidenceRef: "finance/export-1"}}}
	return c, d
}

func TestFinancialEvidenceReviewContract(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	c, d := financialReviewFixture()
	verify := func(c FinancialEvidenceReview, data []byte) error {
		digest := sha256.Sum256(data)
		c.EvidenceSHA256 = hex.EncodeToString(digest[:])
		raw, _ := json.Marshal(c)
		_, e := VerifyFinancialEvidenceReview(raw, ed25519.Sign(priv, raw), pub, data, time.Now())
		return e
	}
	evidence, _ := json.Marshal(d)
	if e := verify(c, evidence); e != nil {
		t.Fatal(e)
	}
	for name, change := range map[string]func(*FinancialEvidenceReview){
		"scope":                 func(c *FinancialEvidenceReview) { c.Scope = "all" },
		"version":               func(c *FinancialEvidenceReview) { c.Version = 2 },
		"batch":                 func(c *FinancialEvidenceReview) { c.BatchSize = 1 },
		"count":                 func(c *FinancialEvidenceReview) { c.SourceRows = 2 },
		"bound":                 func(c *FinancialEvidenceReview) { c.SourceRows = 20001 },
		"expiry":                func(c *FinancialEvidenceReview) { c.ExpiresAt = time.Now().Add(-time.Second) },
		"review before cutover": func(c *FinancialEvidenceReview) { c.ReviewedAt = c.CutoverAt },
		"future review":         func(c *FinancialEvidenceReview) { c.ReviewedAt = time.Now().Add(time.Hour) },
		"production":            func(c *FinancialEvidenceReview) { c.TargetDatabase = "kybern_v2" },
	} {
		t.Run(name, func(t *testing.T) {
			bad := c
			change(&bad)
			if verify(bad, evidence) != ErrConfig {
				t.Fatal("invalid review accepted")
			}
		})
	}
	for _, bad := range []string{
		strings.Replace(string(evidence), `"version":1`, `"version":1,"VERSION":1`, 1),
		strings.Replace(string(evidence), `"reference":"private-ref"`, `"reference":"private-ref","REFERENCE":"private-ref"`, 1),
		strings.Replace(string(evidence), `"version":1`, `"version":1,"unknown":true`, 1),
		strings.Replace(string(evidence), `"evidence_ref":"finance/export-1"`, `"evidence_ref":"private:receipt"`, 1),
		strings.Replace(string(evidence), `"payer_email":"student@example.test"`, `"payer_email":"invalid"`, 1),
		string(evidence) + ` {}`,
	} {
		if verify(c, []byte(bad)) != ErrConfig {
			t.Fatal("invalid evidence JSON accepted")
		}
	}
	digest := sha256.Sum256(evidence)
	c.EvidenceSHA256 = hex.EncodeToString(digest[:])
	raw, _ := json.Marshal(c)
	signature := ed25519.Sign(priv, raw)
	for _, test := range []struct{ raw, signature, key, evidence []byte }{
		{raw, signature, pub, append(append([]byte{}, evidence...), byte(' '))},
		{raw, nil, pub, evidence}, {raw, signature, nil, evidence},
		{append(append([]byte{}, raw...), byte(' ')), signature, pub, evidence},
		{raw, signature, pub, make([]byte, MaxFinancialEvidenceBytes+1)},
	} {
		if _, e := VerifyFinancialEvidenceReview(test.raw, test.signature, ed25519.PublicKey(test.key), test.evidence, time.Now()); e != ErrConfig {
			t.Fatal("unsigned or oversized artifacts accepted")
		}
	}
	if _, e := ValidateFinancialEvidenceReview(t.Context(), VerifiedFinancialEvidenceReview{}, "", ""); e != ErrConfig {
		t.Fatal("unverified review accepted")
	}
}
