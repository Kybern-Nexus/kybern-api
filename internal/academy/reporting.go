package academy

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const PermissionReportingRead = "academy.reporting.read"

var (
	ErrReportingForbidden   = errors.New("academy reporting is forbidden")
	ErrReportingUnavailable = errors.New("academy reporting is unavailable")
)

type CourseAdministrationReport struct {
	CohortID                   CohortID     `json:"cohort_id"`
	CohortCode                 string       `json:"cohort_code"`
	CohortName                 string       `json:"cohort_name"`
	CohortStatus               CohortStatus `json:"cohort_status"`
	CourseID                   CourseID     `json:"course_id"`
	CourseCode                 string       `json:"course_code"`
	CourseName                 string       `json:"course_name"`
	CourseStatus               CourseStatus `json:"course_status"`
	LeadInstructorUserID       UserID       `json:"lead_instructor_user_id"`
	Applications               int64        `json:"applications"`
	DraftApplications          int64        `json:"draft_applications"`
	PaymentPendingApplications int64        `json:"payment_pending_applications"`
	SeatConfirmedApplications  int64        `json:"seat_confirmed_applications"`
	InactiveApplications       int64        `json:"inactive_applications"`
	HeldSeats                  int64        `json:"held_seats"`
	Enrollments                int64        `json:"enrollments"`
	PendingEnrollments         int64        `json:"pending_enrollments"`
	ActiveEnrollments          int64        `json:"active_enrollments"`
	SuspendedEnrollments       int64        `json:"suspended_enrollments"`
	CompletedEnrollments       int64        `json:"completed_enrollments"`
	CancelledEnrollments       int64        `json:"cancelled_enrollments"`
	DisqualifiedEnrollments    int64        `json:"disqualified_enrollments"`
	PaymentLockedEnrollments   int64        `json:"payment_locked_enrollments"`
	CurriculaInReview          int64        `json:"curricula_in_review"`
	UpcomingSessions           int64        `json:"upcoming_sessions"`
	CompletedSessions          int64        `json:"completed_sessions"`
	CancelledSessions          int64        `json:"cancelled_sessions"`
	AttendanceRecords          int64        `json:"attendance_records"`
	Assignments                int64        `json:"assignments"`
	AssignmentSubmissions      int64        `json:"assignment_submissions"`
	AssignmentAwaitingGrade    int64        `json:"assignment_submissions_awaiting_grade"`
	Labs                       int64        `json:"labs"`
	LabSubmissions             int64        `json:"lab_submissions"`
	LabAwaitingReview          int64        `json:"lab_submissions_awaiting_review"`
	OpenDiscussions            int64        `json:"open_discussions"`
	CapstonesAwaitingReview    int64        `json:"capstones_awaiting_review"`
	CapstonesChangesRequested  int64        `json:"capstones_changes_requested"`
	Graduations                int64        `json:"graduations"`
}

type CourseAdministrationTotals struct {
	Courses                    int64
	Applications               int64
	DraftApplications          int64
	PaymentPendingApplications int64
	SeatConfirmedApplications  int64
	InactiveApplications       int64
	HeldSeats                  int64
	Enrollments                int64
	PendingEnrollments         int64
	ActiveEnrollments          int64
	SuspendedEnrollments       int64
	CompletedEnrollments       int64
	CancelledEnrollments       int64
	DisqualifiedEnrollments    int64
	PaymentLockedEnrollments   int64
	CurriculaInReview          int64
	UpcomingSessions           int64
	CompletedSessions          int64
	CancelledSessions          int64
	AttendanceRecords          int64
	Assignments                int64
	AssignmentSubmissions      int64
	AssignmentAwaitingGrade    int64
	Labs                       int64
	LabSubmissions             int64
	LabAwaitingReview          int64
	OpenDiscussions            int64
	CapstonesAwaitingReview    int64
	CapstonesChangesRequested  int64
	Graduations                int64
}

type AcademyAdministrationOverview struct {
	GeneratedAt time.Time
	Items       []CourseAdministrationReport
	Totals      CourseAdministrationTotals
	Limit       int
	Offset      int
}

type CourseAdministrationSnapshot struct {
	GeneratedAt time.Time
	Report      CourseAdministrationReport
}

type EnrollmentAdministrationReport struct {
	EnrollmentID                        EnrollmentID     `json:"enrollment_id"`
	ApplicationID                       ApplicationID    `json:"application_id"`
	CohortID                            CohortID         `json:"cohort_id"`
	CourseID                            CourseID         `json:"course_id"`
	UserID                              UserID           `json:"user_id"`
	DisplayName                         string           `json:"display_name"`
	EnrollmentStatus                    EnrollmentStatus `json:"enrollment_status"`
	PaymentLocked                       bool             `json:"payment_locked"`
	ActivatedAt                         *time.Time       `json:"activated_at"`
	CompletedAt                         *time.Time       `json:"completed_at"`
	CreatedAt                           time.Time        `json:"created_at"`
	UpdatedAt                           time.Time        `json:"updated_at"`
	SessionsStartedSinceActivation      int64            `json:"sessions_started_since_activation"`
	AttendanceRecords                   int64            `json:"attendance_records"`
	AssignmentsAvailableSinceActivation int64            `json:"assignments_available_since_activation"`
	AssignmentSubmissions               int64            `json:"assignment_submissions"`
	GradedAssignmentSubmissions         int64            `json:"graded_assignment_submissions"`
	PassedAssignmentSubmissions         int64            `json:"passed_assignment_submissions"`
	LabsAvailableSinceActivation        int64            `json:"labs_available_since_activation"`
	LabSubmissions                      int64            `json:"lab_submissions"`
	AcceptedLabSubmissions              int64            `json:"accepted_lab_submissions"`
	DiscussionThreads                   int64            `json:"discussion_threads"`
	DiscussionReplies                   int64            `json:"discussion_replies"`
	ActiveDisciplinaryActions           int64            `json:"active_disciplinary_actions"`
	CapstoneStatus                      *CapstoneStatus  `json:"capstone_status"`
	Graduated                           bool             `json:"graduated"`
}

type EnrollmentAdministrationPage struct {
	GeneratedAt time.Time
	Items       []EnrollmentAdministrationReport
	Total       int
	Limit       int
	Offset      int
}

type EnrollmentAdministrationSnapshot struct {
	GeneratedAt time.Time
	Report      EnrollmentAdministrationReport
}

type ReportingStore interface {
	Overview(context.Context, *CohortID, int, int) (AcademyAdministrationOverview, error)
	Course(context.Context, CourseID) (CourseAdministrationSnapshot, error)
	Enrollments(context.Context, CourseID, *EnrollmentStatus, int, int) (EnrollmentAdministrationPage, error)
	Enrollment(context.Context, EnrollmentID) (EnrollmentAdministrationSnapshot, error)
	HasActiveInstructorAssignment(context.Context, CourseID, UserID) (bool, error)
}

type ReportingService struct {
	store      ReportingStore
	authorizer AdministrationAuthorizer
}

func NewReportingService(store ReportingStore, authorizer AdministrationAuthorizer) (*ReportingService, error) {
	if store == nil || authorizer == nil {
		return nil, ErrReportingUnavailable
	}
	return &ReportingService{store: store, authorizer: authorizer}, nil
}

func (service *ReportingService) Overview(ctx context.Context, actor UserID, cohortID *CohortID, limit, offset int) (AcademyAdministrationOverview, error) {
	if err := service.requireReporting(ctx, actor); err != nil {
		return AcademyAdministrationOverview{}, err
	}
	administrator, err := service.hasPermission(ctx, actor, PermissionCourseAdminister)
	if err != nil {
		return AcademyAdministrationOverview{}, err
	}
	if !administrator {
		return AcademyAdministrationOverview{}, ErrReportingForbidden
	}
	if cohortID != nil {
		if err := validateCohortID(*cohortID); err != nil {
			return AcademyAdministrationOverview{}, err
		}
	}
	if err := validatePage(limit, offset); err != nil {
		return AcademyAdministrationOverview{}, err
	}
	value, err := service.store.Overview(ctx, cohortID, limit, offset)
	if err != nil {
		return AcademyAdministrationOverview{}, service.failure("read overview", err)
	}
	return value, nil
}

func (service *ReportingService) Course(ctx context.Context, actor UserID, courseID CourseID) (CourseAdministrationSnapshot, error) {
	if err := service.requireCourse(ctx, actor, courseID); err != nil {
		return CourseAdministrationSnapshot{}, err
	}
	value, err := service.store.Course(ctx, courseID)
	if err != nil {
		return CourseAdministrationSnapshot{}, service.failure("read course report", err)
	}
	return value, nil
}

func (service *ReportingService) Enrollments(ctx context.Context, actor UserID, courseID CourseID, status *EnrollmentStatus, limit, offset int) (EnrollmentAdministrationPage, error) {
	if err := service.requireCourse(ctx, actor, courseID); err != nil {
		return EnrollmentAdministrationPage{}, err
	}
	if status != nil && !status.valid() {
		return EnrollmentAdministrationPage{}, invalidField("enrollment_status", "is unsupported")
	}
	if err := validatePage(limit, offset); err != nil {
		return EnrollmentAdministrationPage{}, err
	}
	value, err := service.store.Enrollments(ctx, courseID, status, limit, offset)
	if err != nil {
		return EnrollmentAdministrationPage{}, service.failure("read enrollment reports", err)
	}
	return value, nil
}

func (service *ReportingService) Enrollment(ctx context.Context, actor UserID, enrollmentID EnrollmentID) (EnrollmentAdministrationSnapshot, error) {
	if err := validateEnrollmentID(enrollmentID); err != nil {
		return EnrollmentAdministrationSnapshot{}, err
	}
	if err := service.requireReporting(ctx, actor); err != nil {
		return EnrollmentAdministrationSnapshot{}, err
	}
	value, err := service.store.Enrollment(ctx, enrollmentID)
	if err != nil {
		return EnrollmentAdministrationSnapshot{}, service.failure("read enrollment report", err)
	}
	if err := service.requireCourseScope(ctx, actor, value.Report.CourseID); err != nil {
		return EnrollmentAdministrationSnapshot{}, err
	}
	return value, nil
}

func (service *ReportingService) requireCourse(ctx context.Context, actor UserID, courseID CourseID) error {
	if err := validateCourseID(courseID); err != nil {
		return err
	}
	if err := service.requireReporting(ctx, actor); err != nil {
		return err
	}
	return service.requireCourseScope(ctx, actor, courseID)
}

func (service *ReportingService) requireCourseScope(ctx context.Context, actor UserID, courseID CourseID) error {
	administrator, err := service.hasPermission(ctx, actor, PermissionCourseAdminister)
	if err != nil {
		return err
	}
	if administrator {
		return nil
	}
	assigned, err := service.store.HasActiveInstructorAssignment(ctx, courseID, actor)
	if err != nil {
		return service.failure("verify course assignment", err)
	}
	if !assigned {
		return ErrReportingForbidden
	}
	return nil
}

func (service *ReportingService) requireReporting(ctx context.Context, actor UserID) error {
	if err := validateUserID("actor_id", actor); err != nil {
		return err
	}
	allowed, err := service.hasPermission(ctx, actor, PermissionReportingRead)
	if err != nil {
		return err
	}
	if !allowed {
		return ErrReportingForbidden
	}
	return nil
}

func (service *ReportingService) hasPermission(ctx context.Context, actor UserID, permission string) (bool, error) {
	allowed, err := service.authorizer.HasPermission(ctx, actor, permission)
	if err != nil {
		return false, fmt.Errorf("%w: authorize %s: %v", ErrReportingUnavailable, permission, err)
	}
	return allowed, nil
}

func (service *ReportingService) failure(operation string, err error) error {
	if errors.Is(err, ErrCourseNotFound) || errors.Is(err, ErrEnrollmentNotFound) || errors.Is(err, ErrInvalidModel) {
		return err
	}
	return fmt.Errorf("%w: %s: %v", ErrReportingUnavailable, operation, err)
}
