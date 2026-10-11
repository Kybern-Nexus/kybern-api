package v1import

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"time"
)

const FinancialWriteIntentScope = "academy_financial_write_intent_review"

type FinancialWriteIntent struct {
	Config
	ReviewedAt             time.Time                `json:"reviewed_at"`
	EnrollmentReviewSHA256 string                   `json:"enrollment_review_sha256"`
	FinancialPlanSHA256    string                   `json:"financial_plan_sha256"`
	Students               []FinancialWriteDecision `json:"students"`
}
type FinancialWriteDecision struct {
	SourceStudentID string `json:"source_student_id"`
	Disposition     string `json:"disposition"`
	ProposalSHA256  string `json:"proposal_sha256,omitempty"`
	HoldReason      string `json:"hold_reason,omitempty"`
	EvidenceRef     string `json:"evidence_ref"`
}
type VerifiedFinancialWriteIntent struct {
	config       FinancialWriteIntent
	enrollment   VerifiedAcademyEnrollmentReview
	plan         VerifiedFinancialPlanReview
	verified     bool
	reviewSHA256 string
}

func (FinancialWriteIntent) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED FINANCIAL WRITE INTENT]")
}
func (FinancialWriteDecision) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED FINANCIAL WRITE DECISION]")
}
func (VerifiedFinancialWriteIntent) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED VERIFIED FINANCIAL WRITE INTENT]")
}

// Proposal digest binds exact signed decision artifacts, not runtime-generated
// receipt issuance times or a native graph. Never use it as a replay receipt.
func FinancialWriteProposalDigest(enrollmentSHA, financialSHA, student string) (string, error) {
	validHash := func(s string) bool {
		b, e := hex.DecodeString(s)
		return e == nil && len(b) == 32 && hex.EncodeToString(b) == s && s != string(bytes.Repeat([]byte{'0'}, 64))
	}
	if !validHash(enrollmentSHA) || !validHash(financialSHA) || !canonicalUUID(student) {
		return "", ErrConfig
	}
	d := sha256.Sum256([]byte("kybern-v1/financial-write-proposal/v1\x00" + enrollmentSHA + "\x00" + financialSHA + "\x00" + student))
	return hex.EncodeToString(d[:]), nil
}

func VerifyFinancialWriteIntent(raw, sig []byte, key ed25519.PublicKey, e VerifiedAcademyEnrollmentReview, p VerifiedFinancialPlanReview, now time.Time) (VerifiedFinancialWriteIntent, error) {
	if len(raw) == 0 || len(raw) > MaxIdentityReviewBytes || len(key) != ed25519.PublicKeySize || len(sig) != ed25519.SignatureSize || !ed25519.Verify(key, raw, sig) || !uniqueFields(raw) || !e.verified || !p.verified || e.reviewKeySHA256 != sha256.Sum256(key) || p.reviewKeySHA256 != sha256.Sum256(key) {
		return VerifiedFinancialWriteIntent{}, ErrConfig
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	digest := sha256.Sum256(raw)
	v := VerifiedFinancialWriteIntent{enrollment: e, plan: p, verified: true, reviewSHA256: hex.EncodeToString(digest[:])}
	if d.Decode(&v.config) != nil || d.Decode(new(any)) != io.EOF || v.validate(now) != nil {
		return VerifiedFinancialWriteIntent{}, ErrConfig
	}
	return v, nil
}

func (v VerifiedFinancialWriteIntent) validate(now time.Time) error {
	c, e, p := v.config, v.enrollment.config, v.plan.config
	b := c.Config
	b.Scope = Scope
	if !v.verified || !v.enrollment.verified || !v.plan.verified || b.validate(now) != nil || c.Scope != FinancialWriteIntentScope || c.Version != 1 || c.BatchSize != 0 || c.CutoverAt.After(now) || e.validate(now) != nil || v.plan.validate(now) != nil || (p.Version != 3 && p.Version != 4) || !sameFinancialSnapshot(c.Config, p.Config) ||
		c.Namespace != p.Namespace || c.Namespace != e.Namespace || c.ActorID != e.ActorID || c.SourceDatabase != e.SourceDatabase || c.TargetDatabase != e.TargetDatabase || c.SourceCommit != e.SourceCommit || c.MigrationTree != e.MigrationTree || !c.CutoverAt.Equal(e.CutoverAt) ||
		e.SourceRows != v.plan.tuition.config.EnrollmentSourceRows || e.SourceSHA256 != v.plan.tuition.config.EnrollmentSourceSHA256 ||
		c.EnrollmentReviewSHA256 != v.enrollment.reviewSHA256 || c.FinancialPlanSHA256 != v.plan.reviewSHA256 ||
		!c.ReviewedAt.After(c.CutoverAt) || c.ReviewedAt.After(now) || !c.ReviewedAt.Before(c.ExpiresAt) || c.ReviewedAt.Before(e.ReviewedAt) || c.ReviewedAt.Before(p.ReviewedAt) || len(c.Students) != len(e.Students) {
		return ErrConfig
	}
	decisions := map[string]AcademyEnrollmentDecision{}
	for _, d := range e.Students {
		decisions[d.SourceID] = d
	}
	for _, d := range c.Students {
		candidate, ok := decisions[d.SourceStudentID]
		if !ok || !validRosterEvidence(d.EvidenceRef) {
			return ErrConfig
		}
		delete(decisions, d.SourceStudentID)
		switch d.Disposition {
		case "propose_write":
			digest, err := FinancialWriteProposalDigest(c.EnrollmentReviewSHA256, c.FinancialPlanSHA256, d.SourceStudentID)
			if err != nil || candidate.Disposition != "candidate" || d.HoldReason != "" || d.ProposalSHA256 != digest || !v.proposable(candidate) {
				return ErrConfig
			}
		case "hold":
			if d.ProposalSHA256 != "" {
				return ErrConfig
			}
			switch d.HoldReason {
			case "prerequisite_held", "lifecycle_evidence_pending", "pending_application_unsupported", "write_review_pending":
			default:
				return ErrConfig
			}
		default:
			return ErrConfig
		}
	}
	if len(decisions) != 0 {
		return ErrConfig
	}
	return nil
}

// Coarse policy only. Runtime prerequisite validation still proves amounts,
// source state and chronology, and later transformation proves native graphs.
func (v VerifiedFinancialWriteIntent) proposable(a AcademyEnrollmentDecision) bool {
	var due int64
	matched := false
	for _, d := range v.plan.tuition.config.Students {
		if d.SourceID == a.SourceID {
			matched = d.Disposition == "candidate" && d.UserID == a.UserID && d.CourseID == a.CourseID
		}
	}
	if !matched {
		return false
	}
	for _, o := range v.plan.config.Obligations {
		if o.SourceStudentID == a.SourceID {
			due = o.AmountDueMinor
		}
	}
	if due <= 0 {
		return false
	}
	evidence := map[string]int64{}
	for _, e := range v.plan.payments.evidence.Rows {
		evidence[e.SourceTable+":"+e.SourceID] = e.AmountMinor
	}
	receipts := map[string]string{}
	for _, r := range v.plan.config.ReceiptDecisions {
		receipts[r.SourceTable+":"+r.SourceID] = r.Disposition
	}
	var total int64
	for _, d := range v.plan.config.Allocations {
		if d.SourceStudentID == a.SourceID {
			key := d.SourceTable + ":" + d.SourceID
			amount := evidence[key]
			if d.Disposition != "allocate" || amount <= 0 || amount > due-total || (receipts[key] != "historical" && receipts[key] != "reissue") {
				return false
			}
			total += amount
		}
	}
	for _, d := range v.plan.config.InstallmentDecisions {
		if d.SourceStudentID == a.SourceID {
			switch d.Disposition {
			case "full_payment":
				return total == due
			case "installments":
				return d.Plan != nil && d.Plan.ActivatedAt != nil && total >= d.Plan.InitialAmountMinor
			default:
				return false
			}
		}
	}
	return false
}

type FinancialWriteIntentReport struct {
	RunID                      string `json:"run_id"`
	Status                     string `json:"status"`
	ProposedWrites             int    `json:"proposed_writes"`
	Held                       int    `json:"held_students"`
	SignatureBindingsValidated bool   `json:"signature_bindings_validated"`
	PrerequisitesRechecked     bool   `json:"prerequisites_rechecked"`
	ApplyEnabled               bool   `json:"apply_enabled"`
	TargetWritten              bool   `json:"target_written"`
	FullMigrationComplete      bool   `json:"full_migration_complete"`
}

// Read-only recheck, not a write lease. Apply must independently recheck source,
// dedicated write permission, destination mappings and journal under one TX.
func ValidateFinancialWriteIntent(ctx context.Context, v VerifiedFinancialWriteIntent, sourceURL, targetURL string) (FinancialWriteIntentReport, error) {
	r := FinancialWriteIntentReport{Status: "blocked"}
	if v.validate(time.Now()) != nil {
		return r, ErrConfig
	}
	r.RunID = v.config.RunID
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	if _, err := ValidateFinancialPlanReview(ctx, v.plan, sourceURL, targetURL); err != nil {
		return r, err
	}
	if _, err := ValidateAcademyEnrollmentReview(ctx, v.enrollment, sourceURL, targetURL); err != nil {
		return r, err
	}
	if err := v.validate(time.Now()); err != nil {
		return r, err
	}
	for _, d := range v.config.Students {
		if d.Disposition == "propose_write" {
			r.ProposedWrites++
		} else {
			r.Held++
		}
	}
	r.Status = "financial_write_intent_validated_read_only"
	r.SignatureBindingsValidated = true
	r.PrerequisitesRechecked = true
	return r, nil
}
