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

const PermissionApplyLearningHistory = "academy.legacy_learning.apply"

type LearningActorEvidence struct {
	SourceTable string `json:"source_table"`
	SourceID    string `json:"source_id"`
	UserID      string `json:"user_id"`
	EvidenceRef string `json:"evidence_ref"`
}

func (a LearningActorEvidence) valid() bool {
	return (SourcePrincipalRef{Table: a.SourceTable, ID: a.SourceID}).valid() && canonicalUUID(a.UserID) && validRosterEvidence(a.EvidenceRef)
}

type LearningRecordingDecision struct {
	Disposition string                 `json:"disposition"` // publish or hold
	HoldReason  string                 `json:"hold_reason,omitempty"`
	PublishedAt *time.Time             `json:"published_at,omitempty"`
	Publisher   *LearningActorEvidence `json:"publisher,omitempty"`
}
type LearningSessionDecision struct {
	SourceID                       string                     `json:"source_id"`
	Disposition                    string                     `json:"disposition"`
	HoldReason                     string                     `json:"hold_reason,omitempty"`
	EvidenceRef                    string                     `json:"evidence_ref,omitempty"`
	DurationMinutes                int                        `json:"duration_minutes,omitempty"`
	Creator                        *LearningActorEvidence     `json:"creator,omitempty"`
	UseStartsAtForInvalidCreatedAt bool                       `json:"use_starts_at_for_invalid_created_at,omitempty"`
	AcceptScheduleDifference       bool                       `json:"accept_schedule_difference,omitempty"`
	AcceptDerivedCompleted         bool                       `json:"accept_derived_completed,omitempty"`
	Recording                      *LearningRecordingDecision `json:"recording,omitempty"`
}
type LearningAttendanceDecision struct {
	SourceID                      string `json:"source_id"`
	Disposition                   string `json:"disposition"`
	HoldReason                    string `json:"hold_reason,omitempty"`
	EnrollmentID                  string `json:"enrollment_id,omitempty"`
	EvidenceRef                   string `json:"evidence_ref,omitempty"`
	UseSessionStartForMissingJoin bool   `json:"use_session_start_for_missing_join,omitempty"`
}
type LearningWeekRecordingDecision struct {
	SourceID        string                     `json:"source_id"`
	SessionSourceID string                     `json:"session_source_id,omitempty"`
	Disposition     string                     `json:"disposition"` // alias, publish, hold
	HoldReason      string                     `json:"hold_reason,omitempty"`
	Recording       *LearningRecordingDecision `json:"recording,omitempty"`
	EvidenceRef     string                     `json:"evidence_ref,omitempty"`
}
type LearningSessionReview struct {
	Config
	TargetSchemaVersion      int                             `json:"target_schema_version"`
	ReviewedAt               time.Time                       `json:"reviewed_at"`
	ScheduleToleranceSeconds int                             `json:"schedule_tolerance_seconds"`
	Sessions                 []LearningSessionDecision       `json:"sessions"`
	Attendance               []LearningAttendanceDecision    `json:"attendance"`
	WeekRecordings           []LearningWeekRecordingDecision `json:"week_recordings"`
}
type VerifiedLearningSessions struct {
	config   LearningSessionReview
	digest   [32]byte
	verified bool
}

func (LearningSessionReview) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED LEARNING SESSION REVIEW]")
}
func (VerifiedLearningSessions) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED VERIFIED LEARNING SESSIONS]")
}

func VerifyLearningSessions(raw, sig []byte, key ed25519.PublicKey, now time.Time) (VerifiedLearningSessions, error) {
	if len(raw) == 0 || len(raw) > MaxIdentityReviewBytes || len(key) != ed25519.PublicKeySize || len(sig) != ed25519.SignatureSize || !ed25519.Verify(key, raw, sig) || !uniqueFields(raw) {
		return VerifiedLearningSessions{}, ErrConfig
	}
	v := VerifiedLearningSessions{verified: true}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&v.config) != nil || d.Decode(new(any)) != io.EOF || v.validate(now) != nil {
		return VerifiedLearningSessions{}, ErrConfig
	}
	intent := v.config
	intent.ExpiresAt = time.Time{}
	canonical, _ := json.Marshal(intent)
	v.digest = sha256.Sum256(append([]byte("kybern-v1/learning-session-intent/v1\x00"), canonical...))
	return v, nil
}

func (v VerifiedLearningSessions) validate(now time.Time) error {
	c := v.config
	b := c.Config
	b.Scope = Scope
	b.Version = 1
	b.BatchSize = 0
	if !v.verified || b.validate(now) != nil || c.Scope != LearningSessionScope || (c.Version != 1 && c.Version != 2) || c.BatchSize != 0 || c.TargetSchemaVersion != AcademyApplyTargetVersion || c.SourceRows < 1 || c.SourceRows > 1000 || int64(len(c.Sessions)+len(c.Attendance)+len(c.WeekRecordings)) != c.SourceRows || !projectionDate(c.CutoverAt) || c.CutoverAt.After(now) || c.ReviewedAt.Before(c.CutoverAt) || c.ReviewedAt.After(now) || !c.ReviewedAt.Before(c.ExpiresAt) || c.ScheduleToleranceSeconds < 0 || c.ScheduleToleranceSeconds > 3600 {
		return ErrConfig
	}
	seen := map[string]bool{}
	imports := map[string]bool{}
	for _, d := range c.Sessions {
		if !canonicalLegacyInteger(&d.SourceID) || seen[d.SourceID] {
			return ErrConfig
		}
		seen[d.SourceID] = true
		if d.Disposition == "hold" {
			if !learningHold(d.HoldReason) || d.EvidenceRef != "" || d.DurationMinutes != 0 || d.Creator != nil || d.Recording != nil || d.UseStartsAtForInvalidCreatedAt || d.AcceptScheduleDifference || d.AcceptDerivedCompleted {
				return ErrConfig
			}
			continue
		}
		if d.Disposition != "import" || d.HoldReason != "" || !validRosterEvidence(d.EvidenceRef) || d.DurationMinutes < 15 || d.DurationMinutes > 720 || d.Creator == nil || !d.Creator.valid() || !learningRecordingValid(d.Recording, c.CutoverAt) {
			return ErrConfig
		}
		imports[d.SourceID] = true
	}
	seen = map[string]bool{}
	for _, d := range c.Attendance {
		if !canonicalLegacyInteger(&d.SourceID) || seen[d.SourceID] {
			return ErrConfig
		}
		seen[d.SourceID] = true
		if d.Disposition == "hold" {
			if !learningHold(d.HoldReason) || d.EnrollmentID != "" || d.EvidenceRef != "" || d.UseSessionStartForMissingJoin {
				return ErrConfig
			}
			continue
		}
		if d.Disposition != "import" || d.HoldReason != "" || !canonicalUUID(d.EnrollmentID) || !validRosterEvidence(d.EvidenceRef) {
			return ErrConfig
		}
	}
	seen = map[string]bool{}
	for _, d := range c.WeekRecordings {
		if !canonicalLegacyInteger(&d.SourceID) || seen[d.SourceID] {
			return ErrConfig
		}
		seen[d.SourceID] = true
		if d.Disposition == "hold" {
			if !learningHold(d.HoldReason) || d.SessionSourceID != "" || d.EvidenceRef != "" || d.Recording != nil {
				return ErrConfig
			}
			continue
		}
		if !imports[d.SessionSourceID] || !validRosterEvidence(d.EvidenceRef) || d.HoldReason != "" {
			return ErrConfig
		}
		if d.Disposition == "alias" {
			if d.Recording != nil {
				return ErrConfig
			}
		} else if d.Disposition != "publish" || d.Recording == nil || d.Recording.Disposition != "publish" || !learningRecordingValid(d.Recording, c.CutoverAt) {
			return ErrConfig
		}
	}
	return nil
}
func learningRecordingValid(d *LearningRecordingDecision, cutover time.Time) bool {
	if d == nil {
		return true
	}
	if d.Disposition == "hold" {
		return learningHold(d.HoldReason) && d.PublishedAt == nil && d.Publisher == nil
	}
	return d.Disposition == "publish" && d.HoldReason == "" && d.PublishedAt != nil && projectionDate(*d.PublishedAt) && !d.PublishedAt.After(cutover) && d.Publisher != nil && d.Publisher.valid()
}
func learningHold(s string) bool {
	switch s {
	case "identity_unresolved", "routing_unresolved", "missing_evidence", "invalid_source", "not_historical", "locked_recording", "invalid_media", "ambiguous_relationship":
		return true
	}
	return false
}
