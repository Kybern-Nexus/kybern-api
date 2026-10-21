package academy

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
)

// LegacyCapstoneGraph contains one surviving V1 submission, not an invented
// revision history. The migration orchestrator must verify source-bound review
// and publication evidence before invoking this internal persistence port.
// Approval does not imply permission to publish an alumni profile.
type LegacyCapstoneGraph struct {
	Capstone                    Capstone
	Graduation                  *Graduation
	Alumni                      *AlumniProfile
	ExpectedEnrollmentUpdatedAt time.Time
}

// LegacyCapstoneReviewerLookup keeps Identity lookup behind its owning module's
// API; the Academy adapter must not query auth tables directly.
type LegacyCapstoneReviewerLookup interface {
	LegacyCapstoneReviewerExists(context.Context, UserID) (bool, error)
}

func (LegacyCapstoneGraph) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED LEGACY CAPSTONE GRAPH]")
}

var legacyAlumniSlug = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

func (g LegacyCapstoneGraph) Validate() error {
	c := g.Capstone
	if c.Validate() != nil || g.ExpectedEnrollmentUpdatedAt.IsZero() || len(c.Revisions) != 1 || c.RevisionCount != 1 || c.CurrentRevisionID == nil || c.SubmittedAt == nil {
		return ErrInvalidModel
	}
	r := c.Revisions[0]
	if r.Validate() != nil || r.ID != *c.CurrentRevisionID || r.CapstoneID != c.ID || r.RevisionNumber != 1 || r.CapstoneDraft != c.CapstoneDraft || !r.SubmittedAt.Equal(*c.SubmittedAt) || r.SubmittedAt.Before(c.CreatedAt) || r.SubmittedAt.After(c.UpdatedAt) {
		return ErrInvalidModel
	}
	if c.Status == CapstoneStatusSubmitted {
		if len(c.Reviews) != 0 || g.Graduation != nil || g.Alumni != nil {
			return ErrInvalidModel
		}
		return nil
	}
	if len(c.Reviews) != 1 || c.ReviewedAt == nil {
		return ErrInvalidModel
	}
	review := c.Reviews[0]
	if review.Validate() != nil || review.CapstoneID != c.ID || review.RevisionID != r.ID || review.ReviewerUserID == c.UserID || !review.DecidedAt.Equal(*c.ReviewedAt) || review.DecidedAt.Before(r.SubmittedAt) || review.DecidedAt.After(c.UpdatedAt) {
		return ErrInvalidModel
	}
	if c.Status == CapstoneStatusChangesRequested {
		if review.Decision != CapstoneReviewChangesRequested || g.Graduation != nil || g.Alumni != nil {
			return ErrInvalidModel
		}
		return nil
	}
	if c.Status != CapstoneStatusApproved || review.Decision != CapstoneReviewApproved || g.Graduation == nil {
		return ErrInvalidModel
	}
	d := *g.Graduation
	if validateGraduationID(d.ID) != nil || d.CapstoneID != c.ID || d.RevisionID != r.ID || d.EnrollmentID != c.EnrollmentID || d.CohortID != c.CohortID || d.CourseID != c.CourseID || d.UserID != c.UserID || d.ApprovedByUserID != review.ReviewerUserID || !d.ApprovedAt.Equal(review.DecidedAt) {
		return ErrInvalidModel
	}
	if g.Alumni == nil {
		return nil
	}
	a := *g.Alumni
	if validateAlumniProfileID(a.ID) != nil || a.GraduationID != d.ID || a.EnrollmentID != c.EnrollmentID || a.CohortID != c.CohortID || a.CourseID != c.CourseID || a.UserID != c.UserID || !legacyAlumniSlug.MatchString(a.Slug) || len(a.Slug) < 10 || len(a.Slug) > 180 || a.Status != AlumniProfilePublished || a.UnpublishedReason != "" || a.UnpublishedAt != nil || a.UnpublishedByUserID != nil || validateTimeline(a.CreatedAt, a.UpdatedAt) != nil || a.CreatedAt.Before(d.ApprovedAt) {
		return ErrInvalidModel
	}
	if validateText("display_name", a.DisplayName, true, 241) != nil || validateText("cohort_name", a.CohortName, true, 160) != nil || validateText("course_name", a.CourseName, true, 160) != nil {
		return ErrInvalidModel
	}
	public := CapstoneDraft{Title: a.CapstoneTitle, Description: a.CapstoneDescription, ArchitectureDiagramURL: a.ArchitectureDiagramURL, LiveDemoURL: a.LiveDemoURL, RepositoryURL: a.RepositoryURL, LinkedInURL: a.LinkedInURL, GitHubURL: a.GitHubURL}
	if public != r.CapstoneDraft {
		return ErrInvalidModel
	}
	return nil
}

// ImportLegacyCapstone inserts historical records and, for an approved graph,
// completes the locked active enrollment. It never overwrites existing history
// and emits no historical business events or notifications.
// The caller owns the bounded transaction, source approval,
// stable ID mappings and journal receipt; any error MUST roll back that entire
// transaction. Replays must consult the journal rather than call this again.
func ImportLegacyCapstone(ctx context.Context, tx database.Transaction, g LegacyCapstoneGraph, reviewers LegacyCapstoneReviewerLookup) error {
	if tx == nil || g.Validate() != nil {
		return ErrInvalidModel
	}
	c := g.Capstone
	e, err := scanEnrollment(tx.QueryRow(ctx, `SELECT `+enrollmentProjection+` FROM academy.enrollments WHERE id=$1::uuid FOR UPDATE`, c.EnrollmentID))
	if err != nil {
		return err
	}
	if !e.UpdatedAt.Equal(g.ExpectedEnrollmentUpdatedAt) || e.CohortID != c.CohortID || e.CourseID != c.CourseID || e.UserID != c.UserID || e.Status != EnrollmentStatusActive || e.PaymentLockID != nil || e.ActivatedAt == nil || c.CreatedAt.Before(*e.ActivatedAt) {
		return ErrCapstoneConflict
	}
	if len(c.Reviews) == 1 {
		if reviewers == nil {
			return ErrInvalidModel
		}
		exists, err := reviewers.LegacyCapstoneReviewerExists(ctx, c.Reviews[0].ReviewerUserID)
		if err != nil {
			return err
		}
		if !exists {
			return ErrInvalidModel
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO academy.capstones (id,enrollment_id,cohort_id,course_id,user_id,title,description,architecture_diagram_url,live_demo_url,repository_url,linkedin_url,github_url,status,revision_count,current_revision_id,submitted_at,reviewed_at,created_at,updated_at) VALUES ($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5::uuid,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15::uuid,$16,$17,$18,$19)`, capstoneArgs(c)...); err != nil {
		return err
	}
	r := c.Revisions[0]
	if _, err := tx.Exec(ctx, `INSERT INTO academy.capstone_revisions (id,capstone_id,revision_number,title,description,architecture_diagram_url,live_demo_url,repository_url,linkedin_url,github_url,submitted_at) VALUES ($1::uuid,$2::uuid,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, r.ID, r.CapstoneID, r.RevisionNumber, r.Title, r.Description, r.ArchitectureDiagramURL, r.LiveDemoURL, r.RepositoryURL, r.LinkedInURL, r.GitHubURL, r.SubmittedAt); err != nil {
		return err
	}
	for _, review := range c.Reviews {
		if _, err := tx.Exec(ctx, `INSERT INTO academy.capstone_reviews(id,capstone_id,revision_id,reviewer_user_id,decision,feedback,decided_at) VALUES($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5,$6,$7)`, review.ID, review.CapstoneID, review.RevisionID, review.ReviewerUserID, review.Decision, review.Feedback, review.DecidedAt); err != nil {
			return err
		}
	}
	if g.Graduation == nil {
		return nil
	}
	d := *g.Graduation
	if err := e.Complete(d.ApprovedAt); err != nil {
		return err
	}
	if _, err := updateDisciplineEnrollment(ctx, tx, e, g.ExpectedEnrollmentUpdatedAt); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO academy.graduations(id,capstone_id,revision_id,enrollment_id,cohort_id,course_id,user_id,approved_by_user_id,approved_at) VALUES($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5::uuid,$6::uuid,$7::uuid,$8::uuid,$9)`, d.ID, d.CapstoneID, d.RevisionID, d.EnrollmentID, d.CohortID, d.CourseID, d.UserID, d.ApprovedByUserID, d.ApprovedAt); err != nil {
		return err
	}
	if g.Alumni == nil {
		return nil
	}
	a := *g.Alumni
	var canonical bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM academy.cohorts h JOIN academy.courses c ON c.cohort_id=h.id WHERE h.id=$1::uuid AND c.id=$2::uuid AND h.name=$3 AND c.name=$4)`, a.CohortID, a.CourseID, a.CohortName, a.CourseName).Scan(&canonical); err != nil {
		return err
	}
	if !canonical {
		return ErrInvalidModel
	}
	_, err = tx.Exec(ctx, `INSERT INTO academy.alumni_profiles(id,graduation_id,enrollment_id,cohort_id,course_id,user_id,slug,display_name,cohort_name,course_name,capstone_title,capstone_description,architecture_diagram_url,live_demo_url,repository_url,linkedin_url,github_url,status,created_at,updated_at) VALUES($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5::uuid,$6::uuid,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19,$20)`, a.ID, a.GraduationID, a.EnrollmentID, a.CohortID, a.CourseID, a.UserID, a.Slug, a.DisplayName, a.CohortName, a.CourseName, a.CapstoneTitle, a.CapstoneDescription, a.ArchitectureDiagramURL, a.LiveDemoURL, a.RepositoryURL, a.LinkedInURL, a.GitHubURL, a.Status, a.CreatedAt, a.UpdatedAt)
	return err
}
