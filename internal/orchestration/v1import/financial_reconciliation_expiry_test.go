package v1import

import (
	"crypto/ed25519"
	"encoding/json"
	"testing"
	"time"
)

func TestFinancialTargetApprovalPublicationExpiry(t *testing.T) {
	intent, _, _, key := financialProjectionSignedFixture(t, "partial", nil)
	c := academyApplyConfig(intent)
	raw, _ := json.Marshal(c)
	now := time.Now()
	approval, err := VerifyAcademyApplyApproval(raw, ed25519.Sign(key, raw), key.Public().(ed25519.PublicKey), intent, now)
	if err != nil || financialTargetApprovalCurrent(approval, now) != nil {
		t.Fatal("valid publication approval rejected", err)
	}
	if financialTargetApprovalCurrent(approval, c.ExpiresAt) != ErrConfig {
		t.Fatal("approval accepted at its exact expiry boundary")
	}
	// Isolate the embedded review's independent lifetime. The production CLI
	// verifies its signature and exact-byte binding before this internal gate.
	approval.intent.plan.payments.evidence.Version = 3
	approval.intent.plan.config.Version = 4
	if financialTargetApprovalCurrent(approval, now) != ErrConfig {
		t.Fatal("missing reference review accepted for publication")
	}
	reference, _, _ := referenceReviewFixture()
	reference.ExpiresAt = now.Add(time.Minute)
	approval.intent.plan.payments.referenceReview = VerifiedFinancialReferenceReview{verified: true, config: reference}
	if financialTargetApprovalCurrent(approval, now) != nil {
		t.Fatal("current reference review rejected for publication")
	}
	reference.ExpiresAt = now
	approval.intent.plan.payments.referenceReview = VerifiedFinancialReferenceReview{verified: true, config: reference}
	if financialTargetApprovalCurrent(approval, now) != ErrConfig {
		t.Fatal("expired reference review accepted for publication")
	}
}
