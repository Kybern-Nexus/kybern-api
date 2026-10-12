package v1import

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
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

func TestFinancialEvidenceReviewCarriesSignedReferenceDisposition(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	now := time.Now().UTC()
	config := validConfig()
	config.CutoverAt = now.Add(-2 * time.Hour)
	config.SourceRows = 2
	source := billing.LegacyFinancialSource{
		Students: []billing.LegacyFinancialStudent{{ID: "student-1", EmailKey: "student@example.test"}},
		Payments: []billing.LegacyFinancialPayment{
			{ID: "1", PartyID: "student-1", Amount: "100", Reference: "private-ref", Gateway: "paystack"},
			{ID: "2", PartyID: "student-1", Amount: "100", Reference: "private-ref", Gateway: "paystack"},
		},
	}
	groupHash := sha256.Sum256([]byte("private-ref"))
	canonical := FinancialReferenceSourceRow{SourceTable: "payment_history", SourceID: "1", EvidenceRef: "finance/duplicate-review"}
	sibling := FinancialReferenceSourceRow{SourceTable: "payment_history", SourceID: "2", EvidenceRef: "finance/duplicate-review"}
	reference := FinancialReferenceReview{Config: config, ReviewedAt: now.Add(-time.Minute), Groups: []FinancialReferenceGroupDecision{{
		ReferenceSHA256: hex.EncodeToString(groupHash[:]), Disposition: "same_payment", Canonical: &canonical,
		Members: []FinancialReferenceSourceRow{canonical, sibling}, EvidenceRef: "finance/duplicate-review",
	}}}
	reference.Scope = FinancialReferenceScope
	if !reference.ReviewedAt.After(config.CutoverAt) {
		t.Fatal("invalid fixture review chronology")
	}
	referenceRaw, _ := json.Marshal(reference)
	referenceSignature := ed25519.Sign(priv, referenceRaw)
	fee := int64(0)
	evidence := FinancialEvidenceDocument{Version: 3, Scope: "normalized_legacy_payment_evidence", Rows: []billing.LegacyPaymentEvidence{{
		SourceTable: "payment_history", SourceID: "1", Kind: "paystack", Reference: "private-ref", AmountMinor: 100,
		Currency: billing.CurrencyNGN, PayerEmailKey: "student@example.test", SettledAt: config.CutoverAt.Add(-time.Minute),
		Status: "success", ProviderTransactionID: "provider-1", EvidenceRef: "finance/duplicate-review", FeeMinor: &fee, FeeEvidenceRef: "finance/fee",
	}}, ReferenceReview: base64.StdEncoding.EncodeToString(referenceRaw), ReferenceSignature: base64.StdEncoding.EncodeToString(referenceSignature)}
	evidenceRaw, _ := json.Marshal(evidence)
	evidenceDigest := sha256.Sum256(evidenceRaw)
	referenceDigest := sha256.Sum256(referenceRaw)
	financialReview := FinancialEvidenceReview{Config: config, ReviewedAt: now, EvidenceSHA256: hex.EncodeToString(evidenceDigest[:]), ReferenceReviewSHA256: hex.EncodeToString(referenceDigest[:])}
	financialReview.Version, financialReview.Scope = 3, FinancialEvidenceScope
	reviewRaw, _ := json.Marshal(financialReview)
	verified, err := VerifyFinancialEvidenceReview(reviewRaw, ed25519.Sign(priv, reviewRaw), pub, evidenceRaw, now)
	if err != nil {
		t.Fatal("signed version 3 evidence rejected:", err)
	}
	excluded, reviewed, err := financialReferenceSelection(source, verified.referenceReview, true)
	if err != nil || !excluded["payment_history:2"] || excluded["payment_history:1"] || len(reviewed) != 0 {
		t.Fatalf("wrong same-payment selection: excluded=%v reviewed=%v err=%v", excluded, reviewed, err)
	}
	if !financialReferenceEvidenceRefsMatch(verified.referenceReview, evidence.Rows) {
		t.Fatal("canonical evidence was not bound to the reference-review evidence")
	}
	evidence.Rows[0].EvidenceRef = "finance/unrelated"
	if financialReferenceEvidenceRefsMatch(verified.referenceReview, evidence.Rows) {
		t.Fatal("unrelated canonical evidence reference accepted")
	}
	// A missing decision is fail-closed: every member of the duplicate group is
	// excluded rather than allowing the first row to become canonical.
	held := reference
	held.Groups = nil
	heldRaw, _ := json.Marshal(held)
	heldVerified, err := VerifyFinancialReferenceReview(heldRaw, ed25519.Sign(priv, heldRaw), pub, now)
	if err != nil {
		t.Fatal("held review rejected:", err)
	}
	heldExcluded, _, err := financialReferenceSelection(source, heldVerified, true)
	if err != nil || !heldExcluded["payment_history:1"] || !heldExcluded["payment_history:2"] {
		t.Fatalf("undecided duplicate was not held: excluded=%v err=%v", heldExcluded, err)
	}
	badSignature := append([]byte(nil), referenceSignature...)
	badSignature[0] ^= 1
	evidence.ReferenceSignature = base64.StdEncoding.EncodeToString(badSignature)
	evidenceRaw, _ = json.Marshal(evidence)
	evidenceDigest = sha256.Sum256(evidenceRaw)
	financialReview.EvidenceSHA256 = hex.EncodeToString(evidenceDigest[:])
	reviewRaw, _ = json.Marshal(financialReview)
	if _, err := VerifyFinancialEvidenceReview(reviewRaw, ed25519.Sign(priv, reviewRaw), pub, evidenceRaw, now); err != ErrConfig {
		t.Fatal("unsigned embedded duplicate decision accepted")
	}
}

func TestFinancialEvidenceReviewV4BindsOriginalArtifacts(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	now := time.Now().UTC()
	config := validConfig()
	config.CutoverAt = now.Add(-2 * time.Hour)
	config.SourceRows = 1
	reference := FinancialReferenceReview{Config: config, ReviewedAt: now.Add(-time.Minute), Groups: nil}
	reference.Scope = FinancialReferenceScope
	referenceRaw, _ := json.Marshal(reference)
	fee := int64(0)
	artifactDigest := sha256.Sum256([]byte("restricted-approved-provider-export"))
	feeDigest := sha256.Sum256([]byte("restricted-fee-statement"))
	evidence := FinancialEvidenceDocument{Version: 4, Scope: "normalized_legacy_payment_evidence", Rows: []billing.LegacyPaymentEvidence{{
		SourceTable: "payment_history", SourceID: "1", Kind: "paystack", Reference: "private-ref", AmountMinor: 100,
		Currency: billing.CurrencyNGN, PayerEmailKey: "student@example.test", SettledAt: config.CutoverAt.Add(-time.Minute),
		Status: "success", ProviderTransactionID: "provider-1", EvidenceRef: "finance/provider-export",
		EvidenceSHA256: hex.EncodeToString(artifactDigest[:]), EvidenceRecordRef: "export-row/17", FeeMinor: &fee,
		FeeEvidenceRef: "finance/provider-fees", FeeEvidenceSHA256: hex.EncodeToString(feeDigest[:]), FeeRecordRef: "fee-row/17",
	}}, ReferenceReview: base64.StdEncoding.EncodeToString(referenceRaw), ReferenceSignature: base64.StdEncoding.EncodeToString(ed25519.Sign(priv, referenceRaw))}
	evidenceRaw, _ := json.Marshal(evidence)
	evidenceDigest := sha256.Sum256(evidenceRaw)
	referenceDigest := sha256.Sum256(referenceRaw)
	review := FinancialEvidenceReview{Config: config, ReviewedAt: now, EvidenceSHA256: hex.EncodeToString(evidenceDigest[:]), ReferenceReviewSHA256: hex.EncodeToString(referenceDigest[:])}
	review.Version, review.Scope = 4, FinancialEvidenceScope
	reviewRaw, _ := json.Marshal(review)
	if _, err := VerifyFinancialEvidenceReview(reviewRaw, ed25519.Sign(priv, reviewRaw), pub, evidenceRaw, now); err != nil {
		t.Fatal("signed artifact-bound evidence v4 rejected:", err)
	}
	legacyEvidence := evidence
	legacyEvidence.Version = 3
	legacyRaw, _ := json.Marshal(legacyEvidence)
	legacyReview := review
	legacyReview.Version = 3
	legacyDigest := sha256.Sum256(legacyRaw)
	legacyReview.EvidenceSHA256 = hex.EncodeToString(legacyDigest[:])
	legacyReviewRaw, _ := json.Marshal(legacyReview)
	if _, err := VerifyFinancialEvidenceReview(legacyReviewRaw, ed25519.Sign(priv, legacyReviewRaw), pub, legacyRaw, now); err != ErrConfig {
		t.Fatal("version 3 silently accepted artifact-binding fields")
	}

	missingHash := evidence
	missingHash.Rows = append([]billing.LegacyPaymentEvidence(nil), evidence.Rows...)
	missingHash.Rows[0].EvidenceSHA256 = ""
	missingRaw, _ := json.Marshal(missingHash)
	missingDigest := sha256.Sum256(missingRaw)
	missingReview := review
	missingReview.EvidenceSHA256 = hex.EncodeToString(missingDigest[:])
	missingReviewRaw, _ := json.Marshal(missingReview)
	if _, err := VerifyFinancialEvidenceReview(missingReviewRaw, ed25519.Sign(priv, missingReviewRaw), pub, missingRaw, now); err != ErrConfig {
		t.Fatal("missing original-artifact digest accepted")
	}

	evidence.Rows[0].EvidenceRecordRef = "private@example.test"
	evidenceRaw, _ = json.Marshal(evidence)
	evidenceDigest = sha256.Sum256(evidenceRaw)
	review.EvidenceSHA256 = hex.EncodeToString(evidenceDigest[:])
	reviewRaw, _ = json.Marshal(review)
	if _, err := VerifyFinancialEvidenceReview(reviewRaw, ed25519.Sign(priv, reviewRaw), pub, evidenceRaw, now); err != ErrConfig {
		t.Fatal("unsafe artifact locator accepted")
	}
}
