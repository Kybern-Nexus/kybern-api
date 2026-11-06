package academy

import (
	"context"
	"errors"
	"reflect"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/jackc/pgx/v5"
)

// LegacyCapstoneContext is a read-only prerequisite, not approval or adoption.
func LegacyCapstoneContext(ctx context.Context, tx database.Transaction, id EnrollmentID) (Enrollment, string, string, bool, error) {
	if tx == nil || validateEnrollmentID(id) != nil {
		return Enrollment{}, "", "", false, ErrInvalidModel
	}
	e, err := scanEnrollment(tx.QueryRow(ctx, `SELECT `+enrollmentProjection+` FROM academy.enrollments WHERE id=$1::uuid`, id))
	if err != nil {
		return e, "", "", false, err
	}
	var cohort, course string
	var receipt bool
	err = tx.QueryRow(ctx, `SELECT h.name,c.name,EXISTS(SELECT 1 FROM academy.legacy_enrollment_receipts WHERE enrollment_id=$1::uuid) OR EXISTS(SELECT 1 FROM academy.legacy_installment_enrollment_receipts WHERE enrollment_id=$1::uuid) FROM academy.cohorts h JOIN academy.courses c ON c.cohort_id=h.id WHERE h.id=$2::uuid AND c.id=$3::uuid`, id, e.CohortID, e.CourseID).Scan(&cohort, &course, &receipt)
	return e, cohort, course, receipt, err
}

// LegacyCapstoneDestinationAbsent rejects native ID, enrollment and public slug
// collisions before a read-only validation reports an importable destination.
func LegacyCapstoneDestinationAbsent(ctx context.Context, tx database.Transaction, g LegacyCapstoneGraph) (bool, error) {
	if tx == nil || g.Validate() != nil {
		return false, ErrInvalidModel
	}
	var absent bool
	slug := ""
	var alumniID any
	if g.Alumni != nil {
		slug = g.Alumni.Slug
		alumniID = g.Alumni.ID
	}
	err := tx.QueryRow(ctx, `SELECT NOT EXISTS(SELECT 1 FROM academy.capstones WHERE id=$1::uuid OR enrollment_id=$2::uuid) AND NOT EXISTS(SELECT 1 FROM academy.capstone_revisions WHERE id=$3::uuid) AND NOT EXISTS(SELECT 1 FROM academy.alumni_profiles WHERE slug=$4 OR id=$5::uuid)`, g.Capstone.ID, g.Capstone.EnrollmentID, g.Capstone.Revisions[0].ID, slug, alumniID).Scan(&absent)
	return absent, err
}

// InspectLegacyCapstoneHistory compares immutable imported history, not today's
// mutable workflow state. Later resubmissions and unpublication are preserved.
func InspectLegacyCapstoneHistory(ctx context.Context, tx database.Transaction, g LegacyCapstoneGraph) (bool, error) {
	if tx == nil || g.Validate() != nil {
		return false, ErrInvalidModel
	}
	c := g.Capstone
	stored, err := scanCapstone(tx.QueryRow(ctx, `SELECT `+capstoneProjection+` FROM academy.capstones WHERE id=$1::uuid`, c.ID))
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if stored.EnrollmentID != c.EnrollmentID || stored.CohortID != c.CohortID || stored.CourseID != c.CourseID || stored.UserID != c.UserID || !stored.CreatedAt.Equal(c.CreatedAt) {
		return false, nil
	}
	r := c.Revisions[0]
	var ok bool
	err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM academy.capstone_revisions WHERE id=$1::uuid AND capstone_id=$2::uuid AND revision_number=$3 AND title=$4 AND description=$5 AND architecture_diagram_url=$6 AND live_demo_url=$7 AND repository_url=$8 AND linkedin_url=$9 AND github_url=$10 AND submitted_at=$11)`, r.ID, r.CapstoneID, r.RevisionNumber, r.Title, r.Description, r.ArchitectureDiagramURL, r.LiveDemoURL, r.RepositoryURL, r.LinkedInURL, r.GitHubURL, r.SubmittedAt).Scan(&ok)
	if err != nil || !ok {
		return false, err
	}
	for _, v := range c.Reviews {
		err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM academy.capstone_reviews WHERE id=$1::uuid AND capstone_id=$2::uuid AND revision_id=$3::uuid AND reviewer_user_id=$4::uuid AND decision=$5 AND feedback=$6 AND decided_at=$7)`, v.ID, v.CapstoneID, v.RevisionID, v.ReviewerUserID, v.Decision, v.Feedback, v.DecidedAt).Scan(&ok)
		if err != nil || !ok {
			return false, err
		}
	}
	if g.Graduation != nil {
		d, err := scanGraduation(tx.QueryRow(ctx, `SELECT `+graduationProjection+` FROM academy.graduations WHERE id=$1::uuid`, g.Graduation.ID))
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		expected := *g.Graduation
		d.ApprovedAt = d.ApprovedAt.UTC()
		expected.ApprovedAt = expected.ApprovedAt.UTC()
		if !reflect.DeepEqual(d, expected) {
			return false, nil
		}
		var completed bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM academy.enrollments WHERE id=$1::uuid AND status='completed' AND completed_at=$2)`, d.EnrollmentID, d.ApprovedAt).Scan(&completed); err != nil || !completed {
			return false, err
		}
	}
	if g.Alumni != nil {
		a, err := scanAlumni(tx.QueryRow(ctx, `SELECT `+alumniProjection+` FROM academy.alumni_profiles WHERE id=$1::uuid`, g.Alumni.ID))
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		// Only normal publication-lifecycle differences are ignored, never source
		// content, slug, identity or original publication date discrepancies.
		a.Status = g.Alumni.Status
		a.UnpublishedReason = g.Alumni.UnpublishedReason
		a.UnpublishedByUserID = g.Alumni.UnpublishedByUserID
		a.UnpublishedAt = g.Alumni.UnpublishedAt
		a.UpdatedAt = g.Alumni.UpdatedAt.UTC()
		a.CreatedAt = a.CreatedAt.UTC()
		expected := *g.Alumni
		expected.CreatedAt = expected.CreatedAt.UTC()
		expected.UpdatedAt = expected.UpdatedAt.UTC()
		if !reflect.DeepEqual(a, expected) {
			return false, nil
		}
	}
	return true, nil
}
