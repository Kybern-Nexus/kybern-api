package academy

import (
	"context"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
)

// InspectLegacyEnrollmentDestination reads the current destination relationship
// and detects an existing enrollment without adopting or changing that record.
func InspectLegacyEnrollmentDestination(ctx context.Context, tx database.Transaction, cohortID CohortID, courseID CourseID, userID UserID) (present, conflict bool, err error) {
	if tx == nil {
		return false, false, ErrAcademyRepositoryUnavailable
	}
	err = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM academy.courses c JOIN academy.cohorts h ON h.id=c.cohort_id WHERE c.id=$1::uuid AND h.id=$2::uuid), EXISTS(SELECT 1 FROM academy.enrollments WHERE user_id=$3::uuid AND course_id=$1::uuid)`, courseID, cohortID, userID).Scan(&present, &conflict)
	if err != nil {
		return false, false, ErrAcademyRepositoryFailure
	}
	return present, conflict, nil
}

// InspectLegacyCourseTuition reads only current catalogue pricing under a
// caller-owned read-only snapshot. It does not reprice an existing obligation.
func InspectLegacyCourseTuition(ctx context.Context, tx database.Transaction, cohortID CohortID, courseID CourseID) (int64, error) {
	if tx == nil {
		return 0, ErrAcademyRepositoryUnavailable
	}
	var amount int64
	if e := tx.QueryRow(ctx, `SELECT tuition_amount_minor FROM academy.courses WHERE id=$1::uuid AND cohort_id=$2::uuid`, courseID, cohortID).Scan(&amount); e != nil {
		return 0, ErrAcademyRepositoryFailure
	}
	return amount, nil
}
