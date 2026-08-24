package academy

import (
	"context"
	"errors"
	"fmt"
	"time"
)

var (
	ErrAttendanceUnavailable = errors.New("academy attendance is unavailable")
	ErrAttendanceForbidden   = errors.New("academy attendance operation is forbidden")
	ErrAttendanceConflict    = errors.New("academy attendance conflicts with current state")
)

type AttendanceStore interface {
	FindClassSession(context.Context, ClassSessionID) (ClassSession, []SessionRecording, error)
	FindAttendanceEnrollment(context.Context, UserID, CourseID) (Enrollment, error)
	FindActiveInstructorAssignment(context.Context, CourseID, UserID, time.Time) (CourseInstructorAssignment, error)
	RecordAttendanceJoin(context.Context, ClassSessionID, EnrollmentID, AttendanceRecordID, time.Time) (ClassSession, AttendanceRecord, bool, error)
	ListLearnerAttendance(context.Context, Enrollment, time.Time, int, int) ([]AttendanceHistoryItem, int, error)
	ListSessionAttendance(context.Context, ClassSessionID, int, int) ([]AttendanceEntry, int, error)
}

type AttendanceService struct {
	store      AttendanceStore
	authorizer AdministrationAuthorizer
	ids        AcademyIDGenerator
	clock      AdministrationClock
}

func NewAttendanceService(store AttendanceStore, authorizer AdministrationAuthorizer, ids AcademyIDGenerator, clock AdministrationClock) (*AttendanceService, error) {
	if store == nil || authorizer == nil || ids == nil || clock == nil {
		return nil, ErrAttendanceUnavailable
	}
	return &AttendanceService{store: store, authorizer: authorizer, ids: ids, clock: clock}, nil
}

func (service *AttendanceService) Join(ctx context.Context, actorID UserID, sessionID ClassSessionID) (JoinClassSessionResult, error) {
	now, err := service.now()
	if err != nil {
		return JoinClassSessionResult{}, err
	}
	if err := validateUserID("actor_id", actorID); err != nil {
		return JoinClassSessionResult{}, err
	}
	if err := validateClassSessionID(sessionID); err != nil {
		return JoinClassSessionResult{}, err
	}
	session, _, err := service.store.FindClassSession(ctx, sessionID)
	if err != nil {
		return JoinClassSessionResult{}, service.storeFailure("find attendance session", err)
	}
	enrollment, err := service.store.FindAttendanceEnrollment(ctx, actorID, session.CourseID)
	if err != nil {
		if errors.Is(err, ErrEnrollmentNotFound) {
			return JoinClassSessionResult{}, ErrAttendanceForbidden
		}
		return JoinClassSessionResult{}, service.storeFailure("find attendance enrollment", err)
	}
	if err := validateAttendanceJoin(session, enrollment, now); err != nil {
		return JoinClassSessionResult{}, err
	}
	id, err := service.ids.NewID()
	if err != nil || !isCanonicalUUID(id) {
		return JoinClassSessionResult{}, fmt.Errorf("%w: attendance record", ErrAcademyIDGenerationFailed)
	}
	storedSession, record, recorded, err := service.store.RecordAttendanceJoin(ctx, session.ID, enrollment.ID, AttendanceRecordID(id), now)
	if err != nil {
		return JoinClassSessionResult{}, service.storeFailure("record attendance join", err)
	}
	return JoinClassSessionResult{Session: storedSession, Attendance: record, MeetingURL: storedSession.MeetingURL, Recorded: recorded}, nil
}

func (service *AttendanceService) History(ctx context.Context, actorID UserID, courseID CourseID, limit, offset int) (AttendanceHistory, error) {
	if err := validateAdministrationListLimit(limit); err != nil || offset < 0 || offset > 1_000_000 {
		if err != nil {
			return AttendanceHistory{}, err
		}
		return AttendanceHistory{}, invalidField("list_offset", "must be between 0 and 1000000")
	}
	now, err := service.now()
	if err != nil {
		return AttendanceHistory{}, err
	}
	if err := validateUserID("actor_id", actorID); err != nil {
		return AttendanceHistory{}, err
	}
	if err := validateCourseID(courseID); err != nil {
		return AttendanceHistory{}, err
	}
	enrollment, err := service.store.FindAttendanceEnrollment(ctx, actorID, courseID)
	if err != nil {
		if errors.Is(err, ErrEnrollmentNotFound) {
			return AttendanceHistory{}, ErrAttendanceForbidden
		}
		return AttendanceHistory{}, service.storeFailure("find attendance history enrollment", err)
	}
	if (enrollment.Status != EnrollmentStatusActive && enrollment.Status != EnrollmentStatusCompleted) ||
		(enrollment.Status == EnrollmentStatusActive && !enrollment.CanAccess()) {
		return AttendanceHistory{}, ErrAttendanceForbidden
	}
	items, total, err := service.store.ListLearnerAttendance(ctx, enrollment, now, limit, offset)
	if err != nil {
		return AttendanceHistory{}, service.storeFailure("list learner attendance", err)
	}
	return AttendanceHistory{Enrollment: enrollment, Items: items, Total: total, Limit: limit, Offset: offset}, nil
}

func (service *AttendanceService) ListSession(ctx context.Context, actorID UserID, sessionID ClassSessionID, limit, offset int) (AttendancePage, error) {
	if err := validateAdministrationListLimit(limit); err != nil || offset < 0 || offset > 1_000_000 {
		if err != nil {
			return AttendancePage{}, err
		}
		return AttendancePage{}, invalidField("list_offset", "must be between 0 and 1000000")
	}
	now, err := service.now()
	if err != nil {
		return AttendancePage{}, err
	}
	session, _, err := service.store.FindClassSession(ctx, sessionID)
	if err != nil {
		return AttendancePage{}, service.storeFailure("find attendance roster session", err)
	}
	if err := service.authorizeManager(ctx, actorID, session.CourseID, now); err != nil {
		return AttendancePage{}, err
	}
	items, total, err := service.store.ListSessionAttendance(ctx, session.ID, limit, offset)
	if err != nil {
		return AttendancePage{}, service.storeFailure("list session attendance", err)
	}
	return AttendancePage{Session: session, Items: items, Total: total, Limit: limit, Offset: offset}, nil
}

func (service *AttendanceService) authorizeManager(ctx context.Context, actorID UserID, courseID CourseID, at time.Time) error {
	if err := validateUserID("actor_id", actorID); err != nil {
		return err
	}
	admin, err := service.authorizer.HasPermission(ctx, actorID, PermissionCourseAdminister)
	if err != nil {
		return fmt.Errorf("%w: authorize attendance administration: %v", ErrAttendanceUnavailable, err)
	}
	if admin {
		return nil
	}
	manager, err := service.authorizer.HasPermission(ctx, actorID, PermissionSessionManage)
	if err != nil {
		return fmt.Errorf("%w: authorize attendance management: %v", ErrAttendanceUnavailable, err)
	}
	if !manager {
		return ErrAttendanceForbidden
	}
	assignment, err := service.store.FindActiveInstructorAssignment(ctx, courseID, actorID, at)
	if err != nil {
		if errors.Is(err, ErrActiveInstructorAssignmentNotFound) {
			return ErrAttendanceForbidden
		}
		return service.storeFailure("find attendance course instructor", err)
	}
	if !assignment.CanManage(courseID, actorID, at) {
		return ErrAttendanceForbidden
	}
	return nil
}

func (service *AttendanceService) now() (time.Time, error) {
	if service == nil || service.store == nil || service.authorizer == nil || service.ids == nil || service.clock == nil {
		return time.Time{}, ErrAttendanceUnavailable
	}
	now := service.clock.Now().UTC()
	if now.IsZero() {
		return time.Time{}, ErrAttendanceUnavailable
	}
	return now, nil
}

func (service *AttendanceService) storeFailure(operation string, err error) error {
	if errors.Is(err, ErrAttendanceForbidden) || errors.Is(err, ErrAttendanceConflict) || errors.Is(err, ErrClassSessionNotFound) || errors.Is(err, ErrEnrollmentNotFound) || errors.Is(err, ErrInvalidModel) {
		return err
	}
	return fmt.Errorf("%w: %s: %v", ErrAttendanceUnavailable, operation, err)
}
