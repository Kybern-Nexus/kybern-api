package academy

import (
	"context"
	"strings"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
)

// ValidateLegacyCohortName applies the live cohort name bounds after the
// migration contract's trim rule. It does not invent missing cohort fields.
func ValidateLegacyCohortName(name string) error {
	return validateText("cohort_name", strings.TrimSpace(name), true, maxNameLength)
}

// ValidateLegacyCurriculumWeek checks source content without manufacturing IDs.
func ValidateLegacyCurriculumWeek(position int, title string) error {
	if position < 1 || position > MaximumCurriculumWeeks {
		return ErrInvalidModel
	}
	return validateText("curriculum_week_title", strings.TrimSpace(title), true, maximumCurriculumWeekTitle)
}

func ValidateLegacyCurriculumLink(title, link string) error {
	if err := validateText("curriculum_material_title", strings.TrimSpace(title), true, maximumCurriculumMaterialName); err != nil {
		return err
	}
	return validateMaterialURL(strings.TrimSpace(link))
}

// ValidateLegacyClassDuration shares class-session bounds without creating a
// fictional scheduled class to validate a reviewed catalogue default.
func ValidateLegacyClassDuration(minutes int) error {
	if minutes < int(minimumClassSessionDuration/time.Minute) || minutes > int(maximumClassSessionDuration/time.Minute) {
		return ErrInvalidModel
	}
	return nil
}

// LegacyCatalogueConflict detects existing rows/IDs/codes without adopting live
// records or touching instructor assignments. Call in a read-only transaction.
func LegacyCatalogueConflict(ctx context.Context, tx database.Transaction, cohort Cohort, course Course) (bool, error) {
	if tx == nil {
		return false, ErrAcademyRepositoryUnavailable
	}
	var exists bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM academy.cohorts WHERE id=$1::uuid OR code=$2) OR EXISTS(SELECT 1 FROM academy.courses WHERE id=$3::uuid OR (cohort_id=$1::uuid AND code=$4)) OR EXISTS(SELECT 1 FROM academy.course_instructor_assignments WHERE id=$5::uuid)`, cohort.ID, cohort.Code, course.ID, course.Code, course.LeadInstructorAssignmentID).Scan(&exists)
	if err != nil {
		return false, ErrAcademyRepositoryFailure
	}
	return exists, nil
}
