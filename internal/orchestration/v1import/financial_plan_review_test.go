package v1import

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/billing"
)

func financialPlanFixture(t *testing.T) (FinancialPlanReview, VerifiedFinancialEvidenceReview, VerifiedFinancialTuitionReview, ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	p, d := financialReviewFixture()
	tu := tuitionReviewFixture()
	tu.Config = p.Config
	tu.Scope = FinancialTuitionScope
	tu.EnrollmentSourceRows = 1
	evidence, _ := json.Marshal(d)
	digest := sha256.Sum256(evidence)
	p.EvidenceSHA256 = hex.EncodeToString(digest[:])
	raw, _ := json.Marshal(p)
	vp, e := VerifyFinancialEvidenceReview(raw, ed25519.Sign(priv, raw), pub, evidence, time.Now())
	if e != nil {
		t.Fatal(e)
	}
	raw, _ = json.Marshal(tu)
	vt, e := VerifyFinancialTuitionReview(raw, ed25519.Sign(priv, raw), pub, time.Now())
	if e != nil {
		t.Fatal(e)
	}
	c := FinancialPlanReview{Config: p.Config, ReviewedAt: time.Now().Add(-time.Second), PaymentReviewSHA256: vp.reviewSHA256, TuitionReviewSHA256: vt.reviewSHA256, Obligations: []billing.LegacyObligationProposal{{SourceStudentID: tu.Students[0].SourceID, AmountDueMinor: 20000, Currency: billing.CurrencyNGN, CreatedAt: p.CutoverAt.Add(-time.Hour), EvidenceRef: "finance/obligation"}}, Allocations: []billing.LegacyAllocationProposal{{SourceTable: "payment_history", SourceID: "1", Disposition: "allocate", SourceStudentID: tu.Students[0].SourceID, EvidenceRef: "finance/allocation"}}}
	c.Scope = FinancialPlanScope
	return c, vp, vt, pub, priv
}

func TestFinancialPlanReviewContract(t *testing.T) {
	c, p, tu, pub, priv := financialPlanFixture(t)
	verify := func(c FinancialPlanReview, p VerifiedFinancialEvidenceReview, tu VerifiedFinancialTuitionReview) error {
		raw, _ := json.Marshal(c)
		_, e := VerifyFinancialPlanReview(raw, ed25519.Sign(priv, raw), pub, p, tu, time.Now())
		return e
	}
	if e := verify(c, p, tu); e != nil {
		t.Fatal(e)
	}
	v2 := c
	v2.Version = 2
	v2.InstallmentDecisions = []billing.LegacyInstallmentDecision{{SourceStudentID: c.Obligations[0].SourceStudentID, Disposition: "hold", HoldReason: "schedule_evidence_missing", EvidenceRef: "finance/schedule"}}
	if e := verify(v2, p, tu); e != nil {
		t.Fatal("signed version 2 rejected", e)
	}
	v3 := v2
	v3.Version = 3
	v3.ReceiptDecisions = []billing.LegacyReceiptDecision{{SourceTable: "payment_history", SourceID: "1", Disposition: "hold", HoldReason: "receipt_evidence_missing", EvidenceRef: "finance/receipt"}}
	if e := verify(v3, p, tu); e != nil {
		t.Fatal("signed receipt review rejected", e)
	}
	v3.Version = 2
	if verify(v3, p, tu) != ErrConfig {
		t.Fatal("v2 silently gained receipt approval")
	}
	v3.Version = 3
	v3.ReceiptDecisions = nil
	if verify(v3, p, tu) != ErrConfig {
		t.Fatal("missing receipt coverage accepted")
	}
	v2raw, _ := json.Marshal(v2)
	if _, err := VerifyFinancialPlanReview(append(v2raw, ' '), ed25519.Sign(priv, v2raw), pub, p, tu, time.Now()); err != ErrConfig {
		t.Fatal("modified signed schedule accepted")
	}
	v2.Version = 1
	if verify(v2, p, tu) != ErrConfig {
		t.Fatal("v1 silently upgraded")
	}
	v2.Version = 2
	v2.InstallmentDecisions[0].EvidenceRef = "private@example.test"
	if verify(v2, p, tu) != ErrConfig {
		t.Fatal("private audit ref accepted")
	}
	base, _ := json.Marshal(c)
	for name, change := range map[string]func(*FinancialPlanReview){
		"scope":             func(c *FinancialPlanReview) { c.Scope = FinancialTuitionScope },
		"version":           func(c *FinancialPlanReview) { c.Version = 2 },
		"hash":              func(c *FinancialPlanReview) { c.PaymentReviewSHA256 = c.TuitionReviewSHA256 },
		"actor":             func(c *FinancialPlanReview) { c.ActorID = c.Namespace },
		"cutover":           func(c *FinancialPlanReview) { c.CutoverAt = c.CutoverAt.Add(-time.Second) },
		"source":            func(c *FinancialPlanReview) { c.SourceSHA256 = c.TuitionReviewSHA256 },
		"expiry":            func(c *FinancialPlanReview) { c.ExpiresAt = time.Now().Add(-time.Second) },
		"coverage":          func(c *FinancialPlanReview) { c.Allocations = nil },
		"future obligation": func(c *FinancialPlanReview) { c.Obligations[0].CreatedAt = time.Now().Add(time.Hour) },
		"bad audit ref":     func(c *FinancialPlanReview) { c.Allocations[0].EvidenceRef = "private@example.test" },
	} {
		t.Run(name, func(t *testing.T) {
			var bad FinancialPlanReview
			if e := json.Unmarshal(base, &bad); e != nil {
				t.Fatal(e)
			}
			change(&bad)
			if verify(bad, p, tu) != ErrConfig {
				t.Fatal("bad plan accepted")
			}
		})
	}
	expired := p
	expired.config.ExpiresAt = time.Now().Add(-time.Second)
	if verify(c, expired, tu) != ErrConfig {
		t.Fatal("expired prerequisite accepted")
	}
	wrongKey := p
	wrongKey.reviewKeySHA256 = [32]byte{}
	if verify(c, wrongKey, tu) != ErrConfig {
		t.Fatal("mixed trusted keys accepted")
	}
	if verify(c, VerifiedFinancialEvidenceReview{}, tu) != ErrConfig {
		t.Fatal("unsigned prerequisite accepted")
	}
	if _, e := ValidateFinancialPlanReview(t.Context(), VerifiedFinancialPlanReview{}, "", ""); e != ErrConfig {
		t.Fatal("unsigned plan accepted")
	}
}

func TestFinancialPlanReviewV4UsesReferenceSelectedPaymentCoverage(t *testing.T) {
	c, payments, tuition, pub, priv := financialPlanFixture(t)
	payments.evidence.Version = 3
	payments.referenceReview = VerifiedFinancialReferenceReview{
		config:   FinancialReferenceReview{Config: payments.config.Config, ReviewedAt: time.Now().Add(-2 * time.Minute)},
		verified: true,
	}
	payments.referenceReview.config.Scope = FinancialReferenceScope
	plan := c
	plan.Version = 4
	plan.InstallmentDecisions = []billing.LegacyInstallmentDecision{{SourceStudentID: plan.Obligations[0].SourceStudentID, Disposition: "hold", HoldReason: "schedule_evidence_missing", EvidenceRef: "finance/schedule"}}
	plan.ReceiptDecisions = []billing.LegacyReceiptDecision{{SourceTable: "payment_history", SourceID: "1", Disposition: "hold", HoldReason: "receipt_evidence_missing", EvidenceRef: "finance/receipt"}}
	raw, _ := json.Marshal(plan)
	if _, err := VerifyFinancialPlanReview(raw, ed25519.Sign(priv, raw), pub, payments, tuition, time.Now()); err != nil {
		t.Fatal("version 4 plan with selected-payment coverage rejected:", err)
	}
	plan.Allocations = nil
	raw, _ = json.Marshal(plan)
	if _, err := VerifyFinancialPlanReview(raw, ed25519.Sign(priv, raw), pub, payments, tuition, time.Now()); err != ErrConfig {
		t.Fatal("missing selected payment allocation accepted")
	}
}

func TestFinancialPlanReviewV5RequiresArtifactBoundEvidenceV4(t *testing.T) {
	c, payments, tuition, pub, priv := financialPlanFixture(t)
	payments.evidence.Version = 4
	payments.referenceReview = VerifiedFinancialReferenceReview{
		config:   FinancialReferenceReview{Config: payments.config.Config, ReviewedAt: time.Now().Add(-2 * time.Minute)},
		verified: true,
	}
	payments.referenceReview.config.Scope = FinancialReferenceScope
	plan := c
	plan.Version = 5
	plan.InstallmentDecisions = []billing.LegacyInstallmentDecision{{SourceStudentID: plan.Obligations[0].SourceStudentID, Disposition: "hold", HoldReason: "schedule_evidence_missing", EvidenceRef: "finance/schedule"}}
	plan.ReceiptDecisions = []billing.LegacyReceiptDecision{{SourceTable: "payment_history", SourceID: "1", Disposition: "hold", HoldReason: "receipt_evidence_missing", EvidenceRef: "finance/receipt"}}
	raw, _ := json.Marshal(plan)
	if _, err := VerifyFinancialPlanReview(raw, ed25519.Sign(priv, raw), pub, payments, tuition, time.Now()); err != nil {
		t.Fatal("version 5 plan with artifact-bound evidence v4 rejected:", err)
	}
	plan.Version = 4
	raw, _ = json.Marshal(plan)
	if _, err := VerifyFinancialPlanReview(raw, ed25519.Sign(priv, raw), pub, payments, tuition, time.Now()); err != ErrConfig {
		t.Fatal("version 4 plan silently consumed evidence v4")
	}
}
