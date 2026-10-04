package v1import

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/billing"
)

func writeIntentFixture(t *testing.T) (FinancialWriteIntent, VerifiedAcademyEnrollmentReview, VerifiedFinancialPlanReview, ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	p, pay, tu, pub, priv := financialPlanFixture(t)
	p.Version = 3
	at := pay.evidence.Rows[0].SettledAt
	secondDue := at.AddDate(0, 0, 30)
	p.InstallmentDecisions = []billing.LegacyInstallmentDecision{{SourceStudentID: tu.config.Students[0].SourceID, Disposition: "installments", EvidenceRef: "finance/installments", Plan: &billing.LegacyInstallmentSchedule{InitialAmountMinor: 80, IntervalDays: 30, GraceDays: 3, CohortStartsAt: at, ActivatedAt: &at, Installments: []billing.LegacyInstallmentRow{{Sequence: 1, AmountDueMinor: 80, DueAt: &at, PaidAt: &at}, {Sequence: 2, AmountDueMinor: 19920, DueAt: &secondDue}}}}}
	p.ReceiptDecisions = []billing.LegacyReceiptDecision{{SourceTable: "payment_history", SourceID: "1", Disposition: "historical", Number: "KYN-TEST-001", AmountMinor: 100, Currency: billing.CurrencyNGN, IssuedAt: &at, EvidenceRef: "finance/receipt"}}
	raw, _ := json.Marshal(p)
	vp, err := VerifyFinancialPlanReview(raw, ed25519.Sign(priv, raw), pub, pay, tu, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	e := AcademyEnrollmentReview{Config: p.Config, ReviewedAt: p.ReviewedAt, Students: []AcademyEnrollmentDecision{{SourceID: tu.config.Students[0].SourceID, UserID: tu.config.Students[0].UserID, CourseID: tu.config.Students[0].CourseID, Status: academy.EnrollmentStatusActive, Disposition: "candidate", EvidenceRef: "migration/enrollment"}}}
	e.Scope = AcademyEnrollmentReviewScope
	e.Version = 1
	e.SourceRows = tu.config.EnrollmentSourceRows
	e.SourceSHA256 = tu.config.EnrollmentSourceSHA256
	raw, _ = json.Marshal(e)
	ve, err := VerifyAcademyEnrollmentReview(raw, ed25519.Sign(priv, raw), pub, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	c := FinancialWriteIntent{Config: p.Config, ReviewedAt: time.Now().Add(-time.Microsecond), EnrollmentReviewSHA256: ve.reviewSHA256, FinancialPlanSHA256: vp.reviewSHA256}
	c.Scope = FinancialWriteIntentScope
	c.Version = 1
	digest, err := FinancialWriteProposalDigest(c.EnrollmentReviewSHA256, c.FinancialPlanSHA256, e.Students[0].SourceID)
	if err != nil {
		t.Fatal(err)
	}
	c.Students = []FinancialWriteDecision{{SourceStudentID: e.Students[0].SourceID, Disposition: "propose_write", ProposalSHA256: digest, EvidenceRef: "approval/financial-proposal"}}
	return c, ve, vp, pub, priv
}

func TestFinancialWriteIntentContract(t *testing.T) {
	c, e, p, pub, priv := writeIntentFixture(t)
	verify := func(c FinancialWriteIntent, e VerifiedAcademyEnrollmentReview, p VerifiedFinancialPlanReview) error {
		raw, _ := json.Marshal(c)
		_, err := VerifyFinancialWriteIntent(raw, ed25519.Sign(priv, raw), pub, e, p, time.Now())
		return err
	}
	if err := verify(c, e, p); err != nil {
		t.Fatal(err)
	}
	base, _ := json.Marshal(c)
	for name, change := range map[string]func(*FinancialWriteIntent){
		"old read-only scope": func(c *FinancialWriteIntent) { c.Scope = FinancialPlanScope },
		"unsupported version": func(c *FinancialWriteIntent) { c.Version = 2 },
		"production target":   func(c *FinancialWriteIntent) { c.TargetDatabase = "kybern_v2" },
		"wrong actor":         func(c *FinancialWriteIntent) { c.ActorID = c.Namespace },
		"namespace":           func(c *FinancialWriteIntent) { c.Namespace = c.RunID },
		"financial hash":      func(c *FinancialWriteIntent) { c.FinancialPlanSHA256 = c.EnrollmentReviewSHA256 },
		"proposal hash":       func(c *FinancialWriteIntent) { c.Students[0].ProposalSHA256 = strings.Repeat("a", 64) },
		"missing row":         func(c *FinancialWriteIntent) { c.Students = nil },
		"duplicate row":       func(c *FinancialWriteIntent) { c.Students = append(c.Students, c.Students[0]) },
		"unknown source":      func(c *FinancialWriteIntent) { c.Students[0].SourceStudentID = c.RunID },
		"old approval":        func(c *FinancialWriteIntent) { c.ReviewedAt = c.CutoverAt },
		"future approval":     func(c *FinancialWriteIntent) { c.ReviewedAt = time.Now().Add(time.Hour) },
		"expired":             func(c *FinancialWriteIntent) { c.ExpiresAt = time.Now().Add(-time.Second) },
		"private evidence":    func(c *FinancialWriteIntent) { c.Students[0].EvidenceRef = "private@example.test" },
		"hold with digest": func(c *FinancialWriteIntent) {
			c.Students[0].Disposition = "hold"
			c.Students[0].HoldReason = "lifecycle_evidence_pending"
		},
	} {
		t.Run(name, func(t *testing.T) {
			var bad FinancialWriteIntent
			_ = json.Unmarshal(base, &bad)
			change(&bad)
			if verify(bad, e, p) != ErrConfig {
				t.Fatal("bad intent accepted")
			}
		})
	}
	for name, change := range map[string]func(*VerifiedAcademyEnrollmentReview, *VerifiedFinancialPlanReview){
		"unverified enrollment": func(e *VerifiedAcademyEnrollmentReview, p *VerifiedFinancialPlanReview) { e.verified = false },
		"wrong enrollment key": func(e *VerifiedAcademyEnrollmentReview, p *VerifiedFinancialPlanReview) {
			e.reviewKeySHA256 = [32]byte{}
		},
		"wrong plan key": func(e *VerifiedAcademyEnrollmentReview, p *VerifiedFinancialPlanReview) {
			p.reviewKeySHA256 = [32]byte{}
		},
		"old financial version": func(e *VerifiedAcademyEnrollmentReview, p *VerifiedFinancialPlanReview) {
			p.config.Version = 2
			p.config.ReceiptDecisions = nil
		},
		"different source snapshot": func(e *VerifiedAcademyEnrollmentReview, p *VerifiedFinancialPlanReview) {
			e.config.SourceSHA256 = strings.Repeat("d", 64)
		},
		"held enrollment": func(e *VerifiedAcademyEnrollmentReview, p *VerifiedFinancialPlanReview) {
			e.config.Students = append([]AcademyEnrollmentDecision(nil), e.config.Students...)
			e.config.Students[0] = AcademyEnrollmentDecision{SourceID: c.Students[0].SourceStudentID, Disposition: "hold", HoldReason: "lifecycle_evidence_pending", EvidenceRef: "migration/hold"}
		},
		"receipt held": func(e *VerifiedAcademyEnrollmentReview, p *VerifiedFinancialPlanReview) {
			p.config.ReceiptDecisions = append([]billing.LegacyReceiptDecision(nil), p.config.ReceiptDecisions...)
			p.config.ReceiptDecisions[0].Disposition = "hold"
		},
	} {
		t.Run(name, func(t *testing.T) {
			e2, p2 := e, p
			change(&e2, &p2)
			if verify(c, e2, p2) != ErrConfig {
				t.Fatal("bad prerequisite accepted")
			}
		})
	}
	c.Students[0] = FinancialWriteDecision{SourceStudentID: c.Students[0].SourceStudentID, Disposition: "hold", HoldReason: "lifecycle_evidence_pending", EvidenceRef: "approval/hold"}
	if verify(c, e, p) != nil {
		t.Fatal("explicit hold rejected")
	}
	raw, _ := json.Marshal(c)
	for _, bad := range []string{string(raw) + " {}", strings.Replace(string(raw), `"version":1`, `"version":1,"VERSION":1`, 1), strings.Replace(string(raw), `"students":`, `"apply_enabled":true,"students":`, 1)} {
		if _, err := VerifyFinancialWriteIntent([]byte(bad), ed25519.Sign(priv, []byte(bad)), pub, e, p, time.Now()); err != ErrConfig {
			t.Fatal("ambiguous JSON accepted")
		}
	}
	_, wrong, _ := ed25519.GenerateKey(rand.Reader)
	if _, err := VerifyFinancialWriteIntent(raw, ed25519.Sign(wrong, raw), pub, e, p, time.Now()); err != ErrConfig {
		t.Fatal("wrong signature accepted")
	}
	if fmt.Sprintf("%+v", c) != "[REDACTED FINANCIAL WRITE INTENT]" {
		t.Fatal("intent leaks")
	}
	if _, err := ValidateFinancialWriteIntent(t.Context(), VerifiedFinancialWriteIntent{}, "", ""); err != ErrConfig {
		t.Fatal("unsigned runtime accepted")
	}
}
