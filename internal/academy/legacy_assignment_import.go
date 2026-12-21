package academy

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/google/uuid"
)

// These are original source facts, not newly authored live assignments/grades.
// Pointers retain the distinction between NULL, empty and whitespace values.
type LegacyAssignmentDefinitionEvidence struct {
	ID           *string    `json:"id"`
	CohortID     *string    `json:"cohort_id"`
	Title        *string    `json:"title"`
	Instructions *string    `json:"assignment_instructions"`
	CreatedAt    *time.Time `json:"created_at"`
	UpdatedAt    *time.Time `json:"updated_at"`
	DueAt        *time.Time `json:"assignment_due_date"`
}
type LegacyAssignmentResultEvidence struct {
	ID         *string    `json:"id"`
	StudentID  *string    `json:"student_id"`
	WeekID     *string    `json:"week_id"`
	Repository *string    `json:"github_url"`
	Status     *string    `json:"status"`
	Feedback   *string    `json:"admin_feedback"`
	CreatedAt  *time.Time `json:"created_at"`
	Score      *string    `json:"score"`
	Files      *string    `json:"submission_file_keys"`
	Comment    *string    `json:"comment"`
}
type LegacyAssignmentDefinition struct {
	ID          string
	CourseID    CourseID
	VersionID   CurriculumVersionID
	WeekID      CurriculumWeekID
	EvidenceRef string
	Source      LegacyAssignmentDefinitionEvidence
}
type LegacyAssignmentResult struct {
	ID           string
	DefinitionID string
	EnrollmentID EnrollmentID
	CourseID     CourseID
	UserID       UserID
	EvidenceRef  string
	Source       LegacyAssignmentResultEvidence
}
type LegacyAssignmentProvenance struct {
	RunID        string
	ActorID      UserID
	CutoverAt    time.Time
	ReviewedAt   time.Time
	SourceDigest [32]byte
	ReviewDigest [32]byte
}

func (LegacyAssignmentDefinition) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED LEGACY ASSIGNMENT]")
}
func (LegacyAssignmentResult) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED LEGACY ASSIGNMENT RESULT]")
}
func legacyValue(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
func legacyPositiveID(s *string) bool {
	n, e := strconv.ParseInt(legacyValue(s), 10, 64)
	return e == nil && n > 0 && strconv.FormatInt(n, 10) == *s
}
func legacyUUID(s string) bool {
	id, e := uuid.Parse(s)
	return e == nil && id != uuid.Nil && id.String() == s
}
func (p LegacyAssignmentProvenance) valid() bool {
	return legacyUUID(p.RunID) && validateUserID("importer", p.ActorID) == nil && !p.CutoverAt.IsZero() && p.ReviewedAt.After(p.CutoverAt) && !p.ReviewedAt.After(time.Now())
}
func (d LegacyAssignmentDefinition) Validate(p LegacyAssignmentProvenance) error {
	s := d.Source
	if !p.valid() || !legacyUUID(d.ID) || !legacyPositiveID(s.ID) || !legacyPositiveID(s.CohortID) || validateCourseID(d.CourseID) != nil || validateCurriculumVersionID(d.VersionID) != nil || validateCurriculumWeekID(d.WeekID) != nil || len(d.EvidenceRef) < 1 || len(d.EvidenceRef) > 255 || s.CreatedAt == nil || s.UpdatedAt == nil || s.DueAt == nil || s.CreatedAt.IsZero() || s.UpdatedAt.Before(*s.CreatedAt) || s.UpdatedAt.After(p.CutoverAt) || !s.DueAt.After(*s.CreatedAt) || s.DueAt.After(p.CutoverAt) || ValidateLegacyAssignmentDefinitionText(strings.TrimSpace(legacyValue(s.Title)), strings.TrimSpace(legacyValue(s.Instructions))) != nil {
		return ErrInvalidModel
	}
	return nil
}
func (r LegacyAssignmentResult) Validate(p LegacyAssignmentProvenance) error {
	s := r.Source
	if !p.valid() || !legacyUUID(r.ID) || !legacyUUID(r.DefinitionID) || !legacyUUID(legacyValue(s.ID)) || !legacyUUID(legacyValue(s.StudentID)) || !legacyPositiveID(s.WeekID) || validateEnrollmentID(r.EnrollmentID) != nil || validateCourseID(r.CourseID) != nil || validateUserID("owner", r.UserID) != nil || len(r.EvidenceRef) < 1 || len(r.EvidenceRef) > 255 || s.CreatedAt == nil || s.CreatedAt.IsZero() || s.CreatedAt.After(p.CutoverAt) || ValidateLegacyAssignmentResultText(strings.TrimSpace(legacyValue(s.Repository)), strings.TrimSpace(legacyValue(s.Feedback)), strings.TrimSpace(legacyValue(s.Comment))) != nil {
		return ErrInvalidModel
	}
	status := legacyValue(s.Status)
	if status == "pending" {
		if s.Score != nil {
			return ErrInvalidModel
		}
	} else if status == "passed" || status == "failed" {
		if s.Score == nil {
			return ErrInvalidModel
		}
	} else {
		return ErrInvalidModel
	}
	if s.Score != nil {
		n, e := strconv.Atoi(*s.Score)
		if e != nil || n < 0 || n > 100 {
			return ErrInvalidModel
		}
	}
	f := strings.TrimSpace(legacyValue(s.Files))
	if strings.TrimSpace(legacyValue(s.Repository)) == "" && (f == "" || f == "{}") {
		return ErrInvalidModel
	}
	return nil
}
func ImportLegacyAssignmentDefinition(ctx context.Context, tx database.Transaction, d LegacyAssignmentDefinition, p LegacyAssignmentProvenance) error {
	if tx == nil || d.Validate(p) != nil {
		return ErrInvalidModel
	}
	raw, _ := json.Marshal(d.Source)
	_, err := tx.Exec(ctx, `INSERT INTO academy.legacy_assignment_definitions(id,source_id,course_id,curriculum_version_id,curriculum_week_id,source_record,source_digest,review_digest,evidence_ref,import_run_id,imported_by_user_id,cutover_at,reviewed_at) VALUES($1::uuid,$2,$3::uuid,$4::uuid,$5::uuid,$6::jsonb,$7,$8,$9,$10::uuid,$11::uuid,$12,$13)`, d.ID, *d.Source.ID, d.CourseID, d.VersionID, d.WeekID, raw, p.SourceDigest[:], p.ReviewDigest[:], d.EvidenceRef, p.RunID, p.ActorID, p.CutoverAt, p.ReviewedAt)
	return err
}
func ImportLegacyAssignmentResult(ctx context.Context, tx database.Transaction, r LegacyAssignmentResult, p LegacyAssignmentProvenance) error {
	if tx == nil || r.Validate(p) != nil {
		return ErrInvalidModel
	}
	raw, _ := json.Marshal(r.Source)
	_, err := tx.Exec(ctx, `INSERT INTO academy.legacy_assignment_results(id,source_id,definition_id,enrollment_id,course_id,user_id,submitted_at,source_record,source_digest,review_digest,evidence_ref,import_run_id,imported_by_user_id,cutover_at,reviewed_at) VALUES($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5::uuid,$6::uuid,$7,$8::jsonb,$9,$10,$11,$12::uuid,$13::uuid,$14,$15)`, r.ID, *r.Source.ID, r.DefinitionID, r.EnrollmentID, r.CourseID, r.UserID, *r.Source.CreatedAt, raw, p.SourceDigest[:], p.ReviewDigest[:], r.EvidenceRef, p.RunID, p.ActorID, p.CutoverAt, p.ReviewedAt)
	return err
}
func InspectLegacyAssignmentDefinition(ctx context.Context, tx database.Transaction, d LegacyAssignmentDefinition, p LegacyAssignmentProvenance) (bool, error) {
	if tx == nil || d.Validate(p) != nil {
		return false, ErrInvalidModel
	}
	raw, _ := json.Marshal(d.Source)
	var ok bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM academy.legacy_assignment_definitions WHERE id=$1::uuid AND source_id=$2 AND course_id=$3::uuid AND curriculum_version_id=$4::uuid AND curriculum_week_id=$5::uuid AND source_record=$6::jsonb AND source_digest=$7 AND review_digest=$8 AND evidence_ref=$9 AND import_run_id=$10::uuid AND imported_by_user_id=$11::uuid AND cutover_at=$12 AND reviewed_at=$13)`, d.ID, *d.Source.ID, d.CourseID, d.VersionID, d.WeekID, raw, p.SourceDigest[:], p.ReviewDigest[:], d.EvidenceRef, p.RunID, p.ActorID, p.CutoverAt, p.ReviewedAt).Scan(&ok)
	return ok, err
}
func InspectLegacyAssignmentResult(ctx context.Context, tx database.Transaction, r LegacyAssignmentResult, p LegacyAssignmentProvenance) (bool, error) {
	if tx == nil || r.Validate(p) != nil {
		return false, ErrInvalidModel
	}
	raw, _ := json.Marshal(r.Source)
	var ok bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM academy.legacy_assignment_results WHERE id=$1::uuid AND source_id=$2::uuid AND definition_id=$3::uuid AND enrollment_id=$4::uuid AND course_id=$5::uuid AND user_id=$6::uuid AND submitted_at=$7 AND source_record=$8::jsonb AND source_digest=$9 AND review_digest=$10 AND evidence_ref=$11 AND import_run_id=$12::uuid AND imported_by_user_id=$13::uuid AND cutover_at=$14 AND reviewed_at=$15)`, r.ID, *r.Source.ID, r.DefinitionID, r.EnrollmentID, r.CourseID, r.UserID, *r.Source.CreatedAt, raw, p.SourceDigest[:], p.ReviewDigest[:], r.EvidenceRef, p.RunID, p.ActorID, p.CutoverAt, p.ReviewedAt).Scan(&ok)
	return ok, err
}
