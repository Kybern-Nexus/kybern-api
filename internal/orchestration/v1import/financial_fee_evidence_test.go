package v1import

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestFinancialFeeEvidenceContract(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	c, d := financialReviewFixture()
	verify := func(c FinancialEvidenceReview, data []byte) error {
		digest := sha256.Sum256(data)
		c.EvidenceSHA256 = hex.EncodeToString(digest[:])
		raw, _ := json.Marshal(c)
		_, err := VerifyFinancialEvidenceReview(raw, ed25519.Sign(priv, raw), pub, data, time.Now())
		return err
	}
	marshal := func() []byte { raw, _ := json.Marshal(d); return raw }
	old := marshal()
	if verify(c, old) != nil {
		t.Fatal("old read-only evidence rejected")
	}
	// Version 1 cannot acquire new decisions, even via an explicit null.
	for _, field := range []string{`"fee_minor":null`, `"fee_minor":0`, `"fee_evidence_ref":"finance/fee"`, `"fee_evidence_ref":null`} {
		bad := strings.Replace(string(old), `"source_table":`, field+`,"source_table":`, 1)
		if verify(c, []byte(bad)) != ErrConfig {
			t.Fatal("v1 fee field accepted")
		}
	}
	c.Version, d.Version = 2, 2
	fee := int64(7)
	d.Rows[0].FeeMinor, d.Rows[0].FeeEvidenceRef = &fee, "finance/provider-fee"
	if verify(c, marshal()) != nil {
		t.Fatal("reviewed fee rejected")
	}
	base := marshal()
	for name, change := range map[string]func(){
		"missing fee":     func() { d.Rows[0].FeeMinor = nil },
		"missing audit":   func() { d.Rows[0].FeeEvidenceRef = "" },
		"private audit":   func() { d.Rows[0].FeeEvidenceRef = "staff@example.test" },
		"negative":        func() { n := int64(-1); d.Rows[0].FeeMinor = &n },
		"over gross":      func() { n := d.Rows[0].AmountMinor + 1; d.Rows[0].FeeMinor = &n },
		"unknown version": func() { d.Version = 3 },
		"old document":    func() { d.Version = 1 },
	} {
		t.Run(name, func(t *testing.T) {
			_ = json.Unmarshal(base, &d)
			change()
			if verify(c, marshal()) != ErrConfig {
				t.Fatal("bad fee evidence accepted")
			}
		})
	}
	_ = json.Unmarshal(base, &d)
	zero := int64(0)
	d.Rows[0].FeeMinor = &zero
	if verify(c, marshal()) != nil {
		t.Fatal("explicitly evidenced zero rejected")
	}
	d.Rows[0].FeeMinor = &d.Rows[0].AmountMinor
	if verify(c, marshal()) != nil {
		t.Fatal("gross-equal fee rejected")
	}
	// Neither an old review nor unsigned fee edits can bind the new bytes.
	c.Version = 1
	if verify(c, base) != ErrConfig {
		t.Fatal("old review promoted")
	}
	c.Version = 2
	h := sha256.Sum256(base)
	c.EvidenceSHA256 = hex.EncodeToString(h[:])
	raw, _ := json.Marshal(c)
	if _, err := VerifyFinancialEvidenceReview(raw, ed25519.Sign(priv, raw), pub, marshal(), time.Now()); err != ErrConfig {
		t.Fatal("fee substitution accepted")
	}
	for _, bad := range []string{
		strings.Replace(string(base), `"fee_minor":7`, `"fee_minor":7,"FEE_MINOR":7`, 1),
		strings.Replace(string(base), `"fee_minor":7`, `"fee_minor":7.5`, 1),
		strings.Replace(string(base), `"fee_minor":7`, `"fee_minor":"7"`, 1),
		strings.Replace(string(base), `"fee_minor":7`, `"fee_minor":9223372036854775808`, 1),
	} {
		if verify(c, []byte(bad)) != ErrConfig {
			t.Fatal("ambiguous/lossy fee JSON accepted")
		}
	}
	if strings.Contains(fmt.Sprintf("%+v", d.Rows[0]), "finance/provider-fee") {
		t.Fatal("fee audit leaks")
	}
	// No float intermediates, including above JavaScript's exact integer range.
	d.Rows[0].AmountMinor = 9007199254740993
	large := int64(9007199254740992)
	d.Rows[0].FeeMinor = &large
	data := marshal()
	if verify(c, data) != nil || !strings.Contains(string(data), `"amount_minor":9007199254740993`) || !strings.Contains(string(data), `"fee_minor":9007199254740992`) {
		t.Fatal("integer fee precision lost")
	}
}

func TestFinancialFeeEvidenceRequiresApprovalRenewal(t *testing.T) {
	intent, enrollment, plan, pub, priv := writeIntentFixture(t)
	document := plan.payments.evidence
	document.Rows = append(document.Rows[:0:0], document.Rows...)
	document.Version = 2
	fee := int64(7)
	document.Rows[0].FeeMinor, document.Rows[0].FeeEvidenceRef = &fee, "finance/provider-fee"
	evidence, _ := json.Marshal(document)
	hash := func(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }
	paymentReview := plan.payments.config
	paymentReview.Version, paymentReview.EvidenceSHA256 = 2, hash(evidence)
	paymentReview.ReviewedAt = time.Now().UTC().Add(-time.Microsecond)
	raw, _ := json.Marshal(paymentReview)
	payments, err := VerifyFinancialEvidenceReview(raw, ed25519.Sign(priv, raw), pub, evidence, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	oldPlan, _ := json.Marshal(plan.config)
	if _, err := VerifyFinancialPlanReview(oldPlan, ed25519.Sign(priv, oldPlan), pub, payments, plan.tuition, time.Now()); err != ErrConfig {
		t.Fatal("old plan acquired new fee evidence")
	}
	renewedPlan := plan.config
	renewedPlan.PaymentReviewSHA256 = payments.reviewSHA256
	renewedPlan.ReviewedAt = time.Now().UTC().Add(-time.Microsecond)
	raw, _ = json.Marshal(renewedPlan)
	freshPlan, err := VerifyFinancialPlanReview(raw, ed25519.Sign(priv, raw), pub, payments, plan.tuition, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	oldIntent, _ := json.Marshal(intent)
	if _, err := VerifyFinancialWriteIntent(oldIntent, ed25519.Sign(priv, oldIntent), pub, enrollment, freshPlan, time.Now()); err != ErrConfig {
		t.Fatal("old intent acquired new fee plan")
	}
	intent.FinancialPlanSHA256 = freshPlan.reviewSHA256
	intent.ReviewedAt = time.Now().UTC().Add(-time.Microsecond)
	intent.Students[0].ProposalSHA256, err = FinancialWriteProposalDigest(intent.EnrollmentReviewSHA256, intent.FinancialPlanSHA256, intent.Students[0].SourceStudentID)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = json.Marshal(intent)
	if _, err := VerifyFinancialWriteIntent(raw, ed25519.Sign(priv, raw), pub, enrollment, freshPlan, time.Now()); err != nil {
		t.Fatal("explicit renewed bundle rejected", err)
	}
}
