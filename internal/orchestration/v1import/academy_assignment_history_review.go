package v1import

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
)

const AcademyAssignmentHistoryScope = "academy_assignment_history_review"

type AcademyAssignmentHistoryReview struct {
	Config
	TargetSchemaVersion int                         `json:"target_schema_version,omitempty"`
	Policy              string                      `json:"policy"`
	ReviewedAt          time.Time                   `json:"reviewed_at"`
	Definitions         []AssignmentHistoryDecision `json:"definitions"`
	Submissions         []AssignmentHistoryDecision `json:"submissions"`
}

// Assent acknowledges the source evidence as read-only history. It is not a
// replacement score, grade, historical author/grader identity or timestamp.
type AssignmentHistoryDecision struct {
	SourceID           string `json:"source_id"`
	EvidenceRef        string `json:"evidence_ref"`
	PreserveAsRecorded *bool  `json:"preserve_as_recorded"`
}

type VerifiedAcademyAssignmentHistory struct {
	config   AcademyAssignmentHistoryReview
	verified bool
	digest   [32]byte
}

func (AcademyAssignmentHistoryReview) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED ASSIGNMENT HISTORY REVIEW]")
}
func (VerifiedAcademyAssignmentHistory) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED VERIFIED ASSIGNMENT HISTORY]")
}

func VerifyAcademyAssignmentHistory(raw, signature []byte, key ed25519.PublicKey, now time.Time) (VerifiedAcademyAssignmentHistory, error) {
	if len(raw) == 0 || len(raw) > MaxIdentityReviewBytes || len(key) != ed25519.PublicKeySize || len(signature) != ed25519.SignatureSize || !ed25519.Verify(key, raw, signature) || !uniqueFields(raw) {
		return VerifiedAcademyAssignmentHistory{}, ErrConfig
	}
	var c AcademyAssignmentHistoryReview
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&c) != nil || d.Decode(new(any)) != io.EOF || c.validate(now) != nil {
		return VerifiedAcademyAssignmentHistory{}, ErrConfig
	}
	intent := c
	intent.ExpiresAt = time.Time{}
	canonical, _ := json.Marshal(intent)
	return VerifiedAcademyAssignmentHistory{config: c, verified: true, digest: sha256.Sum256(append([]byte("kybern-v1/assignment-history-intent/v1\x00"), canonical...))}, nil
}

func (c AcademyAssignmentHistoryReview) validate(now time.Time) error {
	b := c.Config
	b.Scope = Scope
	b.Version = 1
	validVersion := c.Version == 1 && c.TargetSchemaVersion == 0 || c.Version == 2 && c.TargetSchemaVersion == AcademyApplyTargetVersion
	if c.Version == 2 && len(c.Definitions)+len(c.Submissions) > 1000 {
		return ErrConfig
	}
	if b.validate(now) != nil || !validVersion || c.BatchSize != 0 || c.Scope != AcademyAssignmentHistoryScope || c.Policy != "read_only_legacy" || !c.ReviewedAt.After(c.CutoverAt) || c.ReviewedAt.After(now) || !c.ReviewedAt.Before(c.ExpiresAt) || len(c.Definitions) < 1 || len(c.Definitions) > 10000 || int64(len(c.Submissions)) != c.SourceRows || c.SourceRows > 10000 {
		return ErrConfig
	}
	for group, decisions := range [][]AssignmentHistoryDecision{c.Definitions, c.Submissions} {
		seen := map[string]bool{}
		for _, d := range decisions {
			validID := canonicalUUID(d.SourceID)
			if group == 0 {
				validID = canonicalLegacyInteger(&d.SourceID)
			}
			if !validID || seen[d.SourceID] || !validRosterEvidence(d.EvidenceRef) || d.PreserveAsRecorded == nil || !*d.PreserveAsRecorded {
				return ErrConfig
			}
			seen[d.SourceID] = true
		}
	}
	return nil
}

type AcademyAssignmentHistoryReport struct {
	RunID                              string `json:"run_id"`
	Status                             string `json:"status"`
	Definitions                        int    `json:"definitions"`
	Submissions                        int    `json:"submissions"`
	TerminalResults                    int64  `json:"terminal_results"`
	LateSubmissions                    int64  `json:"late_submissions"`
	FileManifestReviewRows             int64  `json:"file_manifest_review_rows"`
	HistoryReviewValidated             bool   `json:"history_review_validated"`
	HistoricalAttributionReconstructed bool   `json:"historical_attribution_reconstructed"`
	EnrollmentVerified                 bool   `json:"enrollment_verified"`
	FilesVerified                      bool   `json:"files_verified"`
	HistoryImported                    bool   `json:"history_imported"`
	TargetWritten                      bool   `json:"target_written"`
	FullMigrationComplete              bool   `json:"full_migration_complete"`
}

func ValidateAcademyAssignmentHistory(ctx context.Context, v VerifiedAcademyAssignmentHistory, sourceURL, targetURL string) (AcademyAssignmentHistoryReport, error) {
	r := AcademyAssignmentHistoryReport{Status: "blocked"}
	c := v.config
	if !v.verified || c.validate(time.Now()) != nil {
		return r, ErrConfig
	}
	r.RunID = c.RunID
	weeks := map[string]assignmentSourceWeek{}
	var submissions []assignmentSourceSubmission
	s, e := inspectAcademyAssignmentRows(ctx, sourceURL, c.CutoverAt, func(w assignmentSourceWeek) { weeks[*w.ID] = w }, func(a assignmentSourceSubmission) { submissions = append(submissions, a) })
	if e != nil {
		return r, e
	}
	if !s.Snapshot.matchesPin(c) || s.Snapshot.Database != c.SourceDatabase || s.Snapshot.Rows != c.SourceRows || s.Snapshot.SHA256 != c.SourceSHA256 || len(s.Reasons) != 0 || s.MissingInstructions != 0 || s.MissingDueDates != 0 || s.DueDatesWithoutDefinition != 0 || s.SubmissionTimestampFallbacks != 0 {
		return r, ErrSource
	}
	late, e := validateAssignmentHistoryRows(c, weeks, submissions)
	if e != nil {
		return r, e
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	db, e := database.Open(ctx, targetURL)
	if e != nil {
		return r, ErrUnavailable
	}
	defer db.Close()
	e = db.WithinTransaction(ctx, func(tx database.Transaction) error {
		if _, e := tx.Exec(ctx, `SET TRANSACTION ISOLATION LEVEL REPEATABLE READ, READ ONLY; SET LOCAL statement_timeout='10s'`); e != nil {
			return ErrUnavailable
		}
		for _, p := range []string{identity.PermissionImportLegacyPrincipals, academy.PermissionCohortAdminister, academy.PermissionAssignmentManage, academy.PermissionRecordMigrationApproval} {
			if e := checkTargetPermission(ctx, tx, c.Config, p); e != nil {
				return e
			}
		}
		return c.validate(time.Now())
	})
	if e != nil {
		return r, safeError(ctx, e)
	}
	r.Status = "history_review_validated_read_only"
	r.Definitions = len(c.Definitions)
	r.Submissions = len(submissions)
	r.TerminalResults = s.GradeReviewRows
	r.FileManifestReviewRows = s.FileManifestReviewRows
	r.LateSubmissions = late
	r.HistoryReviewValidated = true
	return r, nil
}

func validateAssignmentHistoryRows(c AcademyAssignmentHistoryReview, weeks map[string]assignmentSourceWeek, submissions []assignmentSourceSubmission) (int64, error) {
	definitions, results := map[string]bool{}, map[string]bool{}
	for _, d := range c.Definitions {
		definitions[d.SourceID] = true
	}
	for _, d := range c.Submissions {
		results[d.SourceID] = true
	}
	needed := map[string]bool{}
	for id, w := range weeks {
		if strings.TrimSpace(stringValue(w.Instructions)) != "" {
			needed[id] = true
		}
	}
	var late int64
	for _, s := range submissions {
		id, weekID := stringValue(s.ID), stringValue(s.WeekID)
		w, ok := weeks[weekID]
		if !ok || !results[id] || s.CreatedAt == nil || s.CreatedAt.After(c.CutoverAt) || w.CreatedAt == nil || s.CreatedAt.Before(*w.CreatedAt) {
			return 0, ErrSource
		}
		delete(results, id)
		needed[weekID] = true
		if academy.ValidateLegacyAssignmentResultText(strings.TrimSpace(stringValue(s.Repository)), strings.TrimSpace(stringValue(s.Feedback)), strings.TrimSpace(stringValue(s.Comment))) != nil {
			return 0, ErrSource
		}
		if w.DueAt != nil && s.CreatedAt.After(*w.DueAt) {
			late++
		} // Preserve late work, do not move its date.
	}
	for id := range needed {
		w := weeks[id]
		if !definitions[id] || w.CreatedAt == nil || w.UpdatedAt == nil || w.CreatedAt.IsZero() || w.UpdatedAt.Before(*w.CreatedAt) || w.UpdatedAt.After(c.CutoverAt) || w.DueAt == nil || !w.DueAt.After(*w.CreatedAt) || w.DueAt.After(c.CutoverAt) || academy.ValidateLegacyAssignmentDefinitionText(strings.TrimSpace(stringValue(w.Title)), strings.TrimSpace(stringValue(w.Instructions))) != nil {
			return 0, ErrSource
		}
		delete(definitions, id)
	}
	if len(definitions) != 0 || len(results) != 0 {
		return 0, ErrSource
	}
	return late, nil
}
