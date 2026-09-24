package academy

import (
	"context"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
)

// LegacyCatalogueGraph is an already reviewed import candidate. Its assignments
// and approval are NEW migration-time decisions; content retains source dates.
type LegacyCatalogueGraph struct {
	Cohort      Cohort
	Course      Course
	Assignments []CourseInstructorAssignment
	Version     CurriculumVersion
	Review      CurriculumReview
	Content     CurriculumContent
}

func (g LegacyCatalogueGraph) Validate() error {
	if g.Cohort.Validate() != nil || g.Course.Validate() != nil || g.Version.Validate() != nil || g.Review.Validate() != nil || !g.Content.ReadyForReview() {
		return ErrInvalidModel
	}
	if g.Course.CohortID != g.Cohort.ID || g.Version.CourseID != g.Course.ID || g.Content.CurriculumVersionID != g.Version.ID || g.Review.CurriculumVersionID != g.Version.ID {
		return ErrInvalidModel
	}
	if g.Version.Status != CurriculumVersionStatusApproved || g.Version.LatestReviewID == nil || *g.Version.LatestReviewID != g.Review.ID || g.Course.PublishedCurriculumVersionID == nil || *g.Course.PublishedCurriculumVersionID != g.Version.ID || g.Review.Decision != CurriculumReviewDecisionApproved || g.Version.ApprovedAt == nil || !g.Version.ApprovedAt.Equal(g.Review.DecidedAt) {
		return ErrInvalidModel
	}
	if len(g.Assignments) < 1 || len(g.Assignments) > 2 {
		return ErrInvalidModel
	}
	lead, author := false, false
	for _, a := range g.Assignments {
		if a.Validate() != nil || a.CourseID != g.Course.ID || a.RevokedAt != nil || a.AssignedByUserID != g.Review.ReviewerUserID || !a.AssignedAt.Equal(g.Review.DecidedAt) {
			return ErrInvalidModel
		}
		if a.ID == g.Course.LeadInstructorAssignmentID && a.Role == CourseInstructorRoleLead {
			lead = true
		}
		if a.InstructorUserID == g.Version.CreatedByUserID {
			author = true
		}
	}
	if !lead || !author || g.Review.ReviewerUserID == g.Version.CreatedByUserID {
		return ErrInvalidModel
	}
	return nil
}

// LockLegacyCatalogue prevents concurrent administration from racing absence
// checks and replay inspections. The caller must bound the transaction/locks.
func LockLegacyCatalogue(ctx context.Context, tx database.Transaction) error {
	_, err := tx.Exec(ctx, `LOCK TABLE academy.cohorts,academy.courses,academy.course_instructor_assignments,academy.curriculum_versions,academy.curriculum_reviews,academy.curriculum_weeks,academy.curriculum_materials IN SHARE ROW EXCLUSIVE MODE`)
	return err
}

// ImportLegacyCatalogue inserts only: it never adopts or overwrites live rows
// and deliberately emits no historical notifications or business events.
// The caller owns the transaction, authorization, mappings and journal receipt.
func ImportLegacyCatalogue(ctx context.Context, tx database.Transaction, g LegacyCatalogueGraph) error {
	if tx == nil || g.Validate() != nil {
		return ErrInvalidModel
	}
	c := g.Cohort
	if _, err := tx.Exec(ctx, `INSERT INTO academy.cohorts(id,code,name,description,status,capacity,applications_open_at,applications_close_at,starts_at,ends_at,status_changed_at,completed_at,cancelled_at,created_at,updated_at) VALUES($1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`, c.ID, c.Code, c.Name, c.Description, c.Status, c.Capacity, c.ApplicationsOpenAt, c.ApplicationsCloseAt, c.StartsAt, c.EndsAt, c.StatusChangedAt, c.CompletedAt, c.CancelledAt, c.CreatedAt, c.UpdatedAt); err != nil {
		return err
	}
	if _, err := insertCourse(ctx, tx, g.Course); err != nil {
		return err
	}
	for _, a := range g.Assignments {
		if _, err := insertInstructorAssignment(ctx, tx, a); err != nil {
			return err
		}
	}
	// Content triggers require a draft parent; final approval is written only
	// after all content succeeds, before deferred constraints are checked.
	v := g.Version
	v.Status = CurriculumVersionStatusDraft
	v.StatusChangedAt = v.CreatedAt
	v.SubmittedAt = nil
	v.ApprovedAt = nil
	v.LatestReviewID = nil
	v.UpdatedAt = v.CreatedAt
	if _, err := insertCurriculumVersion(ctx, tx, v); err != nil {
		return err
	}
	if err := insertCurriculumContent(ctx, tx, g.Content); err != nil {
		return err
	}
	if _, err := insertCurriculumReview(ctx, tx, g.Review); err != nil {
		return err
	}
	_, err := updateCurriculumVersion(ctx, tx, g.Version, v.UpdatedAt)
	return err
}

// LegacyCataloguePresent verifies graph identities on replay without resetting
// subsequent course edits, instructor revocations, or newer publications.
func LegacyCataloguePresent(ctx context.Context, tx database.Transaction, g LegacyCatalogueGraph) (bool, error) {
	var ok bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM academy.cohorts WHERE id=$1::uuid) AND EXISTS(SELECT 1 FROM academy.courses WHERE id=$2::uuid AND cohort_id=$1::uuid) AND EXISTS(SELECT 1 FROM academy.curriculum_versions WHERE id=$3::uuid AND course_id=$2::uuid) AND EXISTS(SELECT 1 FROM academy.curriculum_reviews WHERE id=$4::uuid AND curriculum_version_id=$3::uuid)`, g.Cohort.ID, g.Course.ID, g.Version.ID, g.Review.ID).Scan(&ok)
	if err != nil || !ok {
		return false, err
	}
	for _, a := range g.Assignments {
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM academy.course_instructor_assignments WHERE id=$1::uuid AND course_id=$2::uuid AND instructor_user_id=$3::uuid)`, a.ID, g.Course.ID, a.InstructorUserID).Scan(&ok); err != nil || !ok {
			return false, err
		}
	}
	for _, w := range g.Content.Weeks {
		if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM academy.curriculum_weeks WHERE id=$1::uuid AND curriculum_version_id=$2::uuid)`, w.ID, g.Version.ID).Scan(&ok); err != nil || !ok {
			return false, err
		}
		for _, m := range w.Materials {
			if err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM academy.curriculum_materials WHERE id=$1::uuid AND curriculum_week_id=$2::uuid)`, m.ID, w.ID).Scan(&ok); err != nil || !ok {
				return false, err
			}
		}
	}
	return true, nil
}
