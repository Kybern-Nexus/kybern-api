package academy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const reportingAggregateProjection = `
    COUNT(*),
    COALESCE(SUM(applications),0),COALESCE(SUM(draft_applications),0),
    COALESCE(SUM(payment_pending_applications),0),COALESCE(SUM(seat_confirmed_applications),0),
    COALESCE(SUM(inactive_applications),0),COALESCE(SUM(held_seats),0),
    COALESCE(SUM(enrollments),0),COALESCE(SUM(pending_enrollments),0),
    COALESCE(SUM(active_enrollments),0),COALESCE(SUM(suspended_enrollments),0),
    COALESCE(SUM(completed_enrollments),0),COALESCE(SUM(cancelled_enrollments),0),
    COALESCE(SUM(disqualified_enrollments),0),COALESCE(SUM(payment_locked_enrollments),0),
    COALESCE(SUM(curricula_in_review),0),COALESCE(SUM(upcoming_sessions),0),
    COALESCE(SUM(completed_sessions),0),COALESCE(SUM(cancelled_sessions),0),
    COALESCE(SUM(attendance_records),0),COALESCE(SUM(assignments),0),
    COALESCE(SUM(assignment_submissions),0),COALESCE(SUM(assignment_submissions_awaiting_grade),0),
    COALESCE(SUM(labs),0),COALESCE(SUM(lab_submissions),0),
    COALESCE(SUM(lab_submissions_awaiting_review),0),COALESCE(SUM(open_discussions),0),
    COALESCE(SUM(capstones_awaiting_review),0),COALESCE(SUM(capstones_changes_requested),0),
    COALESCE(SUM(graduations),0)`

type PostgreSQLReportingStore struct{ db AdministrationDatabase }

func NewPostgreSQLReportingStore(db AdministrationDatabase) *PostgreSQLReportingStore {
	return &PostgreSQLReportingStore{db: db}
}

func NewPostgreSQLReportingService(db AdministrationDatabase, authorizer AdministrationAuthorizer) (*ReportingService, error) {
	if db == nil {
		return nil, ErrReportingUnavailable
	}
	return NewReportingService(NewPostgreSQLReportingStore(db), authorizer)
}

func (store *PostgreSQLReportingStore) Overview(ctx context.Context, cohortID *CohortID, limit, offset int) (AcademyAdministrationOverview, error) {
	if store == nil || store.db == nil {
		return AcademyAdministrationOverview{}, ErrReportingUnavailable
	}
	var filter any
	if cohortID != nil {
		filter = *cohortID
	}
	query := `WITH filtered AS (
        SELECT * FROM academy.course_administration_reports_v1
        WHERE ($1::uuid IS NULL OR cohort_id=$1::uuid)
    ), page AS (
        SELECT * FROM filtered ORDER BY cohort_code,course_code,course_id LIMIT $2 OFFSET $3
    )
    SELECT statement_timestamp(),` + reportingAggregateProjection + `,
           COALESCE((SELECT jsonb_agg(to_jsonb(page) ORDER BY cohort_code,course_code,course_id) FROM page),'[]'::jsonb)
    FROM filtered`
	var value AcademyAdministrationOverview
	var encoded []byte
	err := store.db.QueryRow(ctx, query, filter, limit, offset).Scan(
		&value.GeneratedAt,
		&value.Totals.Courses, &value.Totals.Applications, &value.Totals.DraftApplications,
		&value.Totals.PaymentPendingApplications, &value.Totals.SeatConfirmedApplications,
		&value.Totals.InactiveApplications, &value.Totals.HeldSeats, &value.Totals.Enrollments,
		&value.Totals.PendingEnrollments, &value.Totals.ActiveEnrollments, &value.Totals.SuspendedEnrollments,
		&value.Totals.CompletedEnrollments, &value.Totals.CancelledEnrollments, &value.Totals.DisqualifiedEnrollments,
		&value.Totals.PaymentLockedEnrollments, &value.Totals.CurriculaInReview, &value.Totals.UpcomingSessions,
		&value.Totals.CompletedSessions, &value.Totals.CancelledSessions, &value.Totals.AttendanceRecords,
		&value.Totals.Assignments, &value.Totals.AssignmentSubmissions, &value.Totals.AssignmentAwaitingGrade,
		&value.Totals.Labs, &value.Totals.LabSubmissions, &value.Totals.LabAwaitingReview,
		&value.Totals.OpenDiscussions, &value.Totals.CapstonesAwaitingReview,
		&value.Totals.CapstonesChangesRequested, &value.Totals.Graduations, &encoded,
	)
	if err != nil {
		return AcademyAdministrationOverview{}, mapReportingError("read Academy overview", err)
	}
	if err := json.Unmarshal(encoded, &value.Items); err != nil {
		return AcademyAdministrationOverview{}, fmt.Errorf("decode Academy overview: %w", err)
	}
	value.Limit, value.Offset = limit, offset
	if err := validateCourseReports(value.Items); err != nil {
		return AcademyAdministrationOverview{}, err
	}
	return value, nil
}

func (store *PostgreSQLReportingStore) Course(ctx context.Context, courseID CourseID) (CourseAdministrationSnapshot, error) {
	var value CourseAdministrationSnapshot
	var encoded []byte
	err := store.db.QueryRow(ctx, `SELECT statement_timestamp(),to_jsonb(report) FROM academy.course_administration_reports_v1 AS report WHERE course_id=$1::uuid`, courseID).Scan(&value.GeneratedAt, &encoded)
	if errors.Is(err, pgx.ErrNoRows) {
		return CourseAdministrationSnapshot{}, ErrCourseNotFound
	}
	if err != nil {
		return CourseAdministrationSnapshot{}, mapReportingError("read course report", err)
	}
	if err := json.Unmarshal(encoded, &value.Report); err != nil {
		return CourseAdministrationSnapshot{}, fmt.Errorf("decode course report: %w", err)
	}
	if err := validateCourseReport(value.Report); err != nil {
		return CourseAdministrationSnapshot{}, err
	}
	return value, nil
}

func (store *PostgreSQLReportingStore) Enrollments(ctx context.Context, courseID CourseID, status *EnrollmentStatus, limit, offset int) (EnrollmentAdministrationPage, error) {
	var statusFilter any
	if status != nil {
		statusFilter = *status
	}
	query := `WITH filtered AS (
        SELECT * FROM academy.enrollment_administration_reports_v1
        WHERE course_id=$1::uuid AND ($2::text IS NULL OR enrollment_status=$2)
    ), page AS (
        SELECT * FROM filtered ORDER BY display_name,enrollment_id LIMIT $3 OFFSET $4
    )
    SELECT statement_timestamp(),
           EXISTS(SELECT 1 FROM academy.courses WHERE id=$1::uuid),
           COUNT(*),
           COALESCE((SELECT jsonb_agg(to_jsonb(page) ORDER BY display_name,enrollment_id) FROM page),'[]'::jsonb)
    FROM filtered`
	var value EnrollmentAdministrationPage
	var courseExists bool
	var encoded []byte
	err := store.db.QueryRow(ctx, query, courseID, statusFilter, limit, offset).Scan(&value.GeneratedAt, &courseExists, &value.Total, &encoded)
	if err != nil {
		return EnrollmentAdministrationPage{}, mapReportingError("read enrollment reports", err)
	}
	if !courseExists {
		return EnrollmentAdministrationPage{}, ErrCourseNotFound
	}
	if err := json.Unmarshal(encoded, &value.Items); err != nil {
		return EnrollmentAdministrationPage{}, fmt.Errorf("decode enrollment reports: %w", err)
	}
	value.Limit, value.Offset = limit, offset
	if err := validateEnrollmentReports(value.Items); err != nil {
		return EnrollmentAdministrationPage{}, err
	}
	return value, nil
}

func (store *PostgreSQLReportingStore) Enrollment(ctx context.Context, enrollmentID EnrollmentID) (EnrollmentAdministrationSnapshot, error) {
	var value EnrollmentAdministrationSnapshot
	var encoded []byte
	err := store.db.QueryRow(ctx, `SELECT statement_timestamp(),to_jsonb(report) FROM academy.enrollment_administration_reports_v1 AS report WHERE enrollment_id=$1::uuid`, enrollmentID).Scan(&value.GeneratedAt, &encoded)
	if errors.Is(err, pgx.ErrNoRows) {
		return EnrollmentAdministrationSnapshot{}, ErrEnrollmentNotFound
	}
	if err != nil {
		return EnrollmentAdministrationSnapshot{}, mapReportingError("read enrollment report", err)
	}
	if err := json.Unmarshal(encoded, &value.Report); err != nil {
		return EnrollmentAdministrationSnapshot{}, fmt.Errorf("decode enrollment report: %w", err)
	}
	if err := validateEnrollmentReport(value.Report); err != nil {
		return EnrollmentAdministrationSnapshot{}, err
	}
	return value, nil
}

func (store *PostgreSQLReportingStore) HasActiveInstructorAssignment(ctx context.Context, courseID CourseID, userID UserID) (bool, error) {
	var value bool
	err := store.db.QueryRow(ctx, `SELECT EXISTS (
        SELECT 1 FROM academy.course_instructor_assignments
        WHERE course_id=$1::uuid AND instructor_user_id=$2::uuid AND revoked_at IS NULL
    )`, courseID, userID).Scan(&value)
	if err != nil {
		return false, mapReportingError("verify active instructor assignment", err)
	}
	return value, nil
}

func validateCourseReports(items []CourseAdministrationReport) error {
	for _, item := range items {
		if err := validateCourseReport(item); err != nil {
			return err
		}
	}
	return nil
}

func validateCourseReport(value CourseAdministrationReport) error {
	if err := validateCohortID(value.CohortID); err != nil {
		return err
	}
	if err := validateCourseID(value.CourseID); err != nil {
		return err
	}
	if err := validateUserID("lead_instructor_user_id", value.LeadInstructorUserID); err != nil {
		return err
	}
	if !value.CohortStatus.valid() || !value.CourseStatus.valid() {
		return invalidField("report_status", "contains an unsupported cohort or course status")
	}
	return nil
}

func validateEnrollmentReports(items []EnrollmentAdministrationReport) error {
	for _, item := range items {
		if err := validateEnrollmentReport(item); err != nil {
			return err
		}
	}
	return nil
}

func validateEnrollmentReport(value EnrollmentAdministrationReport) error {
	if err := validateEnrollmentID(value.EnrollmentID); err != nil {
		return err
	}
	if err := validateApplicationID(value.ApplicationID); err != nil {
		return err
	}
	if err := validateCohortID(value.CohortID); err != nil {
		return err
	}
	if err := validateCourseID(value.CourseID); err != nil {
		return err
	}
	if err := validateUserID("user_id", value.UserID); err != nil {
		return err
	}
	if !value.EnrollmentStatus.valid() || value.DisplayName == "" {
		return invalidField("enrollment_report", "contains an invalid status or display name")
	}
	if value.CapstoneStatus != nil && *value.CapstoneStatus != CapstoneStatusDraft && *value.CapstoneStatus != CapstoneStatusSubmitted && *value.CapstoneStatus != CapstoneStatusChangesRequested && *value.CapstoneStatus != CapstoneStatusApproved {
		return invalidField("capstone_status", "is unsupported")
	}
	return nil
}

func mapReportingError(operation string, err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return sanitizedAcademyPostgreSQLError(operation, pgErr)
	}
	return fmt.Errorf("%s: %w", operation, err)
}
