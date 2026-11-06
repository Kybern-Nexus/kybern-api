package v1import

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"time"
)

type CapstoneDecision struct {
	SourceID                    string     `json:"source_id"`
	Disposition                 string     `json:"disposition"`
	HoldReason                  string     `json:"hold_reason,omitempty"`
	EvidenceRef                 string     `json:"evidence_ref,omitempty"`
	EnrollmentID                string     `json:"enrollment_id,omitempty"`
	ExpectedEnrollmentUpdatedAt time.Time  `json:"expected_enrollment_updated_at,omitempty"`
	ReviewerSourceTable         string     `json:"reviewer_source_table,omitempty"`
	ReviewerSourceID            string     `json:"reviewer_source_id,omitempty"`
	ReviewerUserID              string     `json:"reviewer_user_id,omitempty"`
	ReviewAt                    *time.Time `json:"review_at,omitempty"`
	ReviewEvidenceRef           string     `json:"review_evidence_ref,omitempty"`
}

type CapstoneAlumniDecision struct {
	SourceID                      string `json:"source_id"`
	Disposition                   string `json:"disposition"` // publish or hold
	HoldReason                    string `json:"hold_reason,omitempty"`
	CapstoneSourceID              string `json:"capstone_source_id,omitempty"`
	EvidenceRef                   string `json:"evidence_ref,omitempty"`
	UseCutoverForMissingCreatedAt bool   `json:"use_cutover_for_missing_created_at,omitempty"`
}

type CapstoneHistoryReview struct {
	Config
	TargetSchemaVersion int                      `json:"target_schema_version"`
	ReviewedAt          time.Time                `json:"reviewed_at"`
	Capstones           []CapstoneDecision       `json:"capstones"`
	Alumni              []CapstoneAlumniDecision `json:"alumni"`
}

type VerifiedCapstoneHistory struct {
	config   CapstoneHistoryReview
	digest   [32]byte
	verified bool
}

func (CapstoneHistoryReview) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED CAPSTONE HISTORY REVIEW]")
}
func (VerifiedCapstoneHistory) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED VERIFIED CAPSTONE HISTORY]")
}

func VerifyCapstoneHistory(raw, sig []byte, key ed25519.PublicKey, now time.Time) (VerifiedCapstoneHistory, error) {
	if len(raw) == 0 || len(raw) > MaxIdentityReviewBytes || len(key) != ed25519.PublicKeySize || len(sig) != ed25519.SignatureSize || !ed25519.Verify(key, raw, sig) || !uniqueFields(raw) {
		return VerifiedCapstoneHistory{}, ErrConfig
	}
	v := VerifiedCapstoneHistory{verified: true}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&v.config) != nil || d.Decode(new(any)) != io.EOF || v.validate(now) != nil {
		return VerifiedCapstoneHistory{}, ErrConfig
	}
	// A fresh signature may renew only expiry without changing an immutable
	// run's intent. Every source, decision, relationship and schema field stays
	// bound; exact input bytes must still pass Ed25519 verification above.
	intent := v.config
	intent.ExpiresAt = time.Time{}
	canonical, _ := json.Marshal(intent)
	v.digest = sha256.Sum256(append([]byte("kybern-v1/capstone-history-intent/v1\x00"), canonical...))
	return v, nil
}

func (v VerifiedCapstoneHistory) validate(now time.Time) error {
	c := v.config
	base := c.Config
	base.Scope = Scope
	base.Version = 1
	base.BatchSize = 0
	if !v.verified || base.validate(now) != nil || c.Scope != CapstoneHistoryScope || (c.Version != 1 && c.Version != 2) || c.BatchSize != 0 || c.TargetSchemaVersion != AcademyApplyTargetVersion || c.CutoverAt.After(now) || !projectionDate(c.CutoverAt) || c.ReviewedAt.Before(c.CutoverAt) || c.ReviewedAt.After(now) || !c.ReviewedAt.Before(c.ExpiresAt) || c.SourceRows < 1 || c.SourceRows > 1000 || int64(len(c.Capstones)+len(c.Alumni)) != c.SourceRows {
		return ErrConfig
	}
	seen := map[string]bool{}
	enrollments := map[string]bool{}
	imports := map[string]bool{}
	for _, d := range c.Capstones {
		if !canonicalLegacyInteger(&d.SourceID) || seen[d.SourceID] {
			return ErrConfig
		}
		seen[d.SourceID] = true
		if d.Disposition == "hold" {
			if !capstoneHold(d.HoldReason) || d.EvidenceRef != "" || d.EnrollmentID != "" || !d.ExpectedEnrollmentUpdatedAt.IsZero() || d.ReviewerUserID != "" || d.ReviewerSourceTable != "" || d.ReviewerSourceID != "" || d.ReviewAt != nil || d.ReviewEvidenceRef != "" {
				return ErrConfig
			}
			continue
		}
		if d.Disposition != "import" || d.HoldReason != "" || !validRosterEvidence(d.EvidenceRef) || !canonicalUUID(d.EnrollmentID) || enrollments[d.EnrollmentID] || !projectionDate(d.ExpectedEnrollmentUpdatedAt) || d.ExpectedEnrollmentUpdatedAt.After(c.CutoverAt) {
			return ErrConfig
		}
		enrollments[d.EnrollmentID] = true
		imports[d.SourceID] = true
		if d.ReviewAt == nil {
			if d.ReviewerUserID != "" || d.ReviewerSourceTable != "" || d.ReviewerSourceID != "" || d.ReviewEvidenceRef != "" {
				return ErrConfig
			}
		} else if !projectionDate(*d.ReviewAt) || d.ReviewAt.After(c.CutoverAt) || !canonicalUUID(d.ReviewerUserID) || !(SourcePrincipalRef{Table: d.ReviewerSourceTable, ID: d.ReviewerSourceID}).valid() || !validRosterEvidence(d.ReviewEvidenceRef) {
			return ErrConfig
		}
	}
	seen = map[string]bool{}
	publications := map[string]bool{}
	for _, d := range c.Alumni {
		if !canonicalLegacyInteger(&d.SourceID) || seen[d.SourceID] {
			return ErrConfig
		}
		seen[d.SourceID] = true
		if d.Disposition == "hold" {
			if !capstoneHold(d.HoldReason) || d.CapstoneSourceID != "" || d.EvidenceRef != "" || d.UseCutoverForMissingCreatedAt {
				return ErrConfig
			}
			continue
		}
		if d.Disposition != "publish" || d.HoldReason != "" || !imports[d.CapstoneSourceID] || publications[d.CapstoneSourceID] || !validRosterEvidence(d.EvidenceRef) {
			return ErrConfig
		}
		publications[d.CapstoneSourceID] = true
	}
	return nil
}

func capstoneHold(s string) bool {
	switch s {
	case "approval_evidence_missing", "identity_unresolved", "enrollment_unresolved", "invalid_content", "invalid_publication", "ambiguous_relationship", "publication_withheld":
		return true
	}
	return false
}
