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

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
)

const AcademyApplyApprovalScope = "academy_enrollment_apply_approval"
const AcademyApplyTransformation = "academy_enrollment_projection_v1"
const AcademyApplyTargetVersion = 53
const PermissionApplyAcademyImport = "academy.legacy_enrollment.apply"

// Separate apply approval; never a proposal signature promoted to write/replay.
type AcademyApplyApproval struct {
	Config
	ReviewedAt          time.Time `json:"reviewed_at"`
	IntentSHA256        string    `json:"intent_sha256"`
	Transformation      string    `json:"transformation"`
	TargetSchemaVersion int       `json:"target_schema_version"`
}

type VerifiedAcademyApplyApproval struct {
	config       AcademyApplyApproval
	intent       VerifiedFinancialWriteIntent
	verified     bool
	reviewSHA256 string
}

func (AcademyApplyApproval) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED ACADEMY APPLY APPROVAL]")
}
func (VerifiedAcademyApplyApproval) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED VERIFIED ACADEMY APPLY APPROVAL]")
}

func VerifyAcademyApplyApproval(raw, sig []byte, key ed25519.PublicKey, intent VerifiedFinancialWriteIntent, now time.Time) (VerifiedAcademyApplyApproval, error) {
	if len(raw) == 0 || len(raw) > MaxConfigBytes || len(key) != ed25519.PublicKeySize || len(sig) != ed25519.SignatureSize || !ed25519.Verify(key, raw, sig) || !uniqueFields(raw) || intent.enrollment.reviewKeySHA256 != sha256.Sum256(key) {
		return VerifiedAcademyApplyApproval{}, ErrConfig
	}
	h := sha256.Sum256(raw)
	v := VerifiedAcademyApplyApproval{intent: intent, verified: true, reviewSHA256: hex.EncodeToString(h[:])}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&v.config) != nil || d.Decode(new(any)) != io.EOF || v.validate(now) != nil {
		return VerifiedAcademyApplyApproval{}, ErrConfig
	}
	return v, nil
}

func (v VerifiedAcademyApplyApproval) validate(now time.Time) error {
	c, i := v.config, v.intent.config
	b := c.Config
	b.Scope = Scope
	if !v.verified || b.validate(now) != nil || v.intent.validate(now) != nil || c.Version != 1 || c.BatchSize != 0 || c.Scope != AcademyApplyApprovalScope || c.Transformation != AcademyApplyTransformation || c.TargetSchemaVersion != AcademyApplyTargetVersion || c.IntentSHA256 == "" || c.IntentSHA256 != v.intent.reviewSHA256 || v.intent.enrollment.config.Version != 2 || (v.intent.plan.payments.evidence.Version != 2 && v.intent.plan.payments.evidence.Version != 3) || !sameFinancialSnapshot(c.Config, i.Config) || c.RunID != i.RunID || c.Namespace != i.Namespace || c.CutoverAt.After(now) || !c.ReviewedAt.After(c.CutoverAt) || c.ReviewedAt.Before(i.ReviewedAt) || c.ReviewedAt.After(now) || !c.ReviewedAt.Before(c.ExpiresAt) || c.ExpiresAt.After(i.ExpiresAt) {
		return ErrConfig
	}
	return nil
}

type AcademyApplyApprovalReport struct {
	AcademyProjectionReport
	ApplyApprovalValidated      bool `json:"apply_approval_validated"`
	DedicatedPermissionVerified bool `json:"dedicated_permission_verified"`
}

// Validation only: no persistence function is reachable from this command.
// The separate writer repeats authorization under bounded transactional locks,
// source/destination checks, capacity guards and immutable replay provenance.
func ValidateAcademyApplyApproval(ctx context.Context, v VerifiedAcademyApplyApproval, sourceURL, targetURL string) (AcademyApplyApprovalReport, error) {
	r := AcademyApplyApprovalReport{AcademyProjectionReport: AcademyProjectionReport{FinancialWriteIntentReport: FinancialWriteIntentReport{Status: "blocked"}}}
	if v.validate(time.Now()) != nil {
		return r, ErrConfig
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	base, err := PreviewAcademyProjection(ctx, v.intent, sourceURL, targetURL)
	r.AcademyProjectionReport = base
	r.Status = "blocked"
	if err != nil {
		return r, err
	}
	db, err := database.Open(ctx, targetURL)
	if err != nil {
		return r, ErrUnavailable
	}
	defer db.Close()
	err = db.WithinTransaction(ctx, func(tx database.Transaction) error {
		if _, err := tx.Exec(ctx, `SET TRANSACTION ISOLATION LEVEL REPEATABLE READ, READ ONLY; SET LOCAL statement_timeout='10s'`); err != nil {
			return ErrUnavailable
		}
		return checkTargetPermission(ctx, tx, v.config.Config, PermissionApplyAcademyImport)
	})
	if err != nil {
		return r, err
	}
	if v.validate(time.Now()) != nil {
		return r, ErrConfig
	}
	r.ApplyApprovalValidated = true
	r.DedicatedPermissionVerified = true
	r.Status = "academy_apply_approval_validated_read_only"
	return r, nil
}
