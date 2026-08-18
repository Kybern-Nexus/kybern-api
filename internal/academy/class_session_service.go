package academy

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const PermissionSessionManage = "academy.session.manage"

var (
	ErrClassSessionUnavailable = errors.New("academy class sessions are unavailable")
	ErrClassSessionForbidden   = errors.New("academy class session operation is forbidden")
	ErrClassSessionConflict    = errors.New("academy class session conflicts with current state")
	ErrClassSessionNotFound    = errors.New("academy class session not found")
	ErrCurriculumWeekNotFound  = errors.New("academy curriculum week not found")
)

type ClassSessionStore interface {
	FindCourse(context.Context, CourseID) (Course, error)
	FindCohort(context.Context, CohortID) (Cohort, error)
	FindPublishedCurriculumWeek(context.Context, CourseID, CurriculumWeekID) (CurriculumWeek, error)
	FindActiveInstructorAssignment(context.Context, CourseID, UserID, time.Time) (CourseInstructorAssignment, error)
	HasActiveEnrollment(context.Context, UserID, CourseID) (bool, error)
	CreateClassSession(context.Context, ClassSession, UserID, bool) (ClassSession, error)
	FindClassSession(context.Context, ClassSessionID) (ClassSession, []SessionRecording, error)
	ListClassSessions(context.Context, CourseID, int, int) ([]ClassSession, map[ClassSessionID][]SessionRecording, int, error)
	ListClassSessionReschedules(context.Context, ClassSessionID) ([]ClassSessionReschedule, error)
	RescheduleClassSession(context.Context, ClassSession, ClassSessionReschedule, time.Time, UserID, bool) (ClassSession, error)
	CancelClassSession(context.Context, ClassSession, time.Time, UserID, bool) (ClassSession, error)
	PublishSessionRecording(context.Context, ClassSession, SessionRecording, time.Time, UserID, bool) (ClassSession, SessionRecording, error)
}

type ClassSessionService struct {
	store      ClassSessionStore
	authorizer AdministrationAuthorizer
	ids        AcademyIDGenerator
	clock      AdministrationClock
}

type CreateClassSessionInput struct {
	ActorID          UserID
	CourseID         CourseID
	CurriculumWeekID CurriculumWeekID
	Title            string
	MeetingURL       string
	StartsAt         time.Time
	EndsAt           time.Time
}

type RescheduleClassSessionInput struct {
	ActorID           UserID
	SessionID         ClassSessionID
	ExpectedUpdatedAt time.Time
	StartsAt          time.Time
	EndsAt            time.Time
	Reason            string
}

type CancelClassSessionInput struct {
	ActorID           UserID
	SessionID         ClassSessionID
	ExpectedUpdatedAt time.Time
	Reason            string
}

type PublishSessionRecordingInput struct {
	ActorID           UserID
	SessionID         ClassSessionID
	ExpectedUpdatedAt time.Time
	Title             string
	URL               string
}

type ClassSessionResult struct {
	Session     ClassSession
	Status      ClassSessionStatus
	Recordings  []SessionRecording
	Reschedules []ClassSessionReschedule
	CanManage   bool
}

type ClassSessionPage struct {
	Items  []ClassSessionResult
	Total  int
	Limit  int
	Offset int
}

func NewClassSessionService(store ClassSessionStore, authorizer AdministrationAuthorizer, ids AcademyIDGenerator, clock AdministrationClock) (*ClassSessionService, error) {
	if store == nil || authorizer == nil || ids == nil || clock == nil {
		return nil, ErrClassSessionUnavailable
	}
	return &ClassSessionService{store: store, authorizer: authorizer, ids: ids, clock: clock}, nil
}

func (service *ClassSessionService) Create(ctx context.Context, input CreateClassSessionInput) (ClassSessionResult, error) {
	now, err := service.now()
	if err != nil {
		return ClassSessionResult{}, err
	}
	assignmentRequired, err := service.authorizeManagement(ctx, input.ActorID, input.CourseID, now)
	if err != nil {
		return ClassSessionResult{}, err
	}
	course, cohort, week, err := service.deliveryScope(ctx, input.CourseID, input.CurriculumWeekID)
	if err != nil {
		return ClassSessionResult{}, err
	}
	if !input.StartsAt.UTC().After(now) {
		return ClassSessionResult{}, invalidField("starts_at", "must be in the future")
	}
	if err := validateSessionWithinCohort(input.StartsAt.UTC(), input.EndsAt.UTC(), cohort); err != nil {
		return ClassSessionResult{}, err
	}
	id, err := service.newID("class session")
	if err != nil {
		return ClassSessionResult{}, err
	}
	session, err := NewClassSession(ClassSessionID(id), course.ID, week.CurriculumVersionID, week.ID, input.Title, input.MeetingURL, input.StartsAt, input.EndsAt, input.ActorID, now)
	if err != nil {
		return ClassSessionResult{}, err
	}
	stored, err := service.store.CreateClassSession(ctx, session, input.ActorID, assignmentRequired)
	if err != nil {
		return ClassSessionResult{}, service.storeFailure("create class session", err)
	}
	return ClassSessionResult{Session: stored, Status: stored.Status(now), Recordings: []SessionRecording{}, Reschedules: []ClassSessionReschedule{}, CanManage: true}, nil
}

func (service *ClassSessionService) Get(ctx context.Context, actorID UserID, sessionID ClassSessionID) (ClassSessionResult, error) {
	now, err := service.now()
	if err != nil {
		return ClassSessionResult{}, err
	}
	session, recordings, err := service.store.FindClassSession(ctx, sessionID)
	if err != nil {
		return ClassSessionResult{}, service.storeFailure("find class session", err)
	}
	canManage, err := service.authorizeRead(ctx, actorID, session.CourseID, now)
	if err != nil {
		return ClassSessionResult{}, err
	}
	result := ClassSessionResult{Session: session, Status: session.Status(now), Recordings: recordings, Reschedules: []ClassSessionReschedule{}, CanManage: canManage}
	if canManage {
		result.Reschedules, err = service.store.ListClassSessionReschedules(ctx, session.ID)
		if err != nil {
			return ClassSessionResult{}, service.storeFailure("list class session reschedules", err)
		}
	}
	return result, nil
}

func (service *ClassSessionService) ListByCourse(ctx context.Context, actorID UserID, courseID CourseID, limit, offset int) (ClassSessionPage, error) {
	if err := validateAdministrationListLimit(limit); err != nil || offset < 0 || offset > 1_000_000 {
		if err != nil {
			return ClassSessionPage{}, err
		}
		return ClassSessionPage{}, invalidField("list_offset", "must be between 0 and 1000000")
	}
	now, err := service.now()
	if err != nil {
		return ClassSessionPage{}, err
	}
	if _, err := service.store.FindCourse(ctx, courseID); err != nil {
		return ClassSessionPage{}, service.storeFailure("find class session course", err)
	}
	canManage, err := service.authorizeRead(ctx, actorID, courseID, now)
	if err != nil {
		return ClassSessionPage{}, err
	}
	sessions, recordings, total, err := service.store.ListClassSessions(ctx, courseID, limit, offset)
	if err != nil {
		return ClassSessionPage{}, service.storeFailure("list class sessions", err)
	}
	items := make([]ClassSessionResult, 0, len(sessions))
	for _, session := range sessions {
		items = append(items, ClassSessionResult{Session: session, Status: session.Status(now), Recordings: recordings[session.ID], Reschedules: []ClassSessionReschedule{}, CanManage: canManage})
	}
	return ClassSessionPage{Items: items, Total: total, Limit: limit, Offset: offset}, nil
}

func (service *ClassSessionService) Reschedule(ctx context.Context, input RescheduleClassSessionInput) (ClassSessionResult, error) {
	if input.ExpectedUpdatedAt.IsZero() {
		return ClassSessionResult{}, invalidField("expected_updated_at", "is required")
	}
	now, err := service.now()
	if err != nil {
		return ClassSessionResult{}, err
	}
	if err := validateAdministrationUpdate(now, input.ExpectedUpdatedAt); err != nil {
		return ClassSessionResult{}, err
	}
	current, recordings, err := service.store.FindClassSession(ctx, input.SessionID)
	if err != nil {
		return ClassSessionResult{}, service.storeFailure("find class session", err)
	}
	assignmentRequired, err := service.authorizeManagement(ctx, input.ActorID, current.CourseID, now)
	if err != nil {
		return ClassSessionResult{}, err
	}
	_, cohort, _, err := service.deliveryScope(ctx, current.CourseID, current.CurriculumWeekID)
	if err != nil {
		return ClassSessionResult{}, err
	}
	if !input.StartsAt.UTC().After(now) {
		return ClassSessionResult{}, invalidField("starts_at", "must be in the future")
	}
	if err := validateReason("reschedule_reason", input.Reason); err != nil {
		return ClassSessionResult{}, err
	}
	if err := validateSessionWithinCohort(input.StartsAt.UTC(), input.EndsAt.UTC(), cohort); err != nil {
		return ClassSessionResult{}, err
	}
	updated, err := current.Reschedule(input.StartsAt, input.EndsAt, now)
	if err != nil {
		return ClassSessionResult{}, err
	}
	id, err := service.newID("class session reschedule")
	if err != nil {
		return ClassSessionResult{}, err
	}
	change := ClassSessionReschedule{ID: ClassSessionRescheduleID(id), SessionID: current.ID, ActorID: input.ActorID, PreviousStartsAt: current.StartsAt, PreviousEndsAt: current.EndsAt, NewStartsAt: updated.StartsAt, NewEndsAt: updated.EndsAt, Reason: input.Reason, CreatedAt: now}
	if err := change.Validate(); err != nil {
		return ClassSessionResult{}, err
	}
	stored, err := service.store.RescheduleClassSession(ctx, updated, change, input.ExpectedUpdatedAt, input.ActorID, assignmentRequired)
	if err != nil {
		return ClassSessionResult{}, service.storeFailure("reschedule class session", err)
	}
	history, err := service.store.ListClassSessionReschedules(ctx, stored.ID)
	if err != nil {
		return ClassSessionResult{}, service.storeFailure("list class session reschedules", err)
	}
	return ClassSessionResult{Session: stored, Status: stored.Status(now), Recordings: recordings, Reschedules: history, CanManage: true}, nil
}

func (service *ClassSessionService) Cancel(ctx context.Context, input CancelClassSessionInput) (ClassSessionResult, error) {
	if input.ExpectedUpdatedAt.IsZero() {
		return ClassSessionResult{}, invalidField("expected_updated_at", "is required")
	}
	now, err := service.now()
	if err != nil {
		return ClassSessionResult{}, err
	}
	if err := validateAdministrationUpdate(now, input.ExpectedUpdatedAt); err != nil {
		return ClassSessionResult{}, err
	}
	current, recordings, err := service.store.FindClassSession(ctx, input.SessionID)
	if err != nil {
		return ClassSessionResult{}, service.storeFailure("find class session", err)
	}
	assignmentRequired, err := service.authorizeManagement(ctx, input.ActorID, current.CourseID, now)
	if err != nil {
		return ClassSessionResult{}, err
	}
	updated, err := current.Cancel(input.Reason, now)
	if err != nil {
		return ClassSessionResult{}, err
	}
	stored, err := service.store.CancelClassSession(ctx, updated, input.ExpectedUpdatedAt, input.ActorID, assignmentRequired)
	if err != nil {
		return ClassSessionResult{}, service.storeFailure("cancel class session", err)
	}
	return ClassSessionResult{Session: stored, Status: stored.Status(now), Recordings: recordings, Reschedules: []ClassSessionReschedule{}, CanManage: true}, nil
}

func (service *ClassSessionService) PublishRecording(ctx context.Context, input PublishSessionRecordingInput) (ClassSessionResult, error) {
	if input.ExpectedUpdatedAt.IsZero() {
		return ClassSessionResult{}, invalidField("expected_updated_at", "is required")
	}
	now, err := service.now()
	if err != nil {
		return ClassSessionResult{}, err
	}
	if err := validateAdministrationUpdate(now, input.ExpectedUpdatedAt); err != nil {
		return ClassSessionResult{}, err
	}
	current, _, err := service.store.FindClassSession(ctx, input.SessionID)
	if err != nil {
		return ClassSessionResult{}, service.storeFailure("find class session", err)
	}
	assignmentRequired, err := service.authorizeManagement(ctx, input.ActorID, current.CourseID, now)
	if err != nil {
		return ClassSessionResult{}, err
	}
	if current.CancelledAt != nil || now.Before(current.StartsAt) {
		return ClassSessionResult{}, ErrClassSessionConflict
	}
	id, err := service.newID("session recording")
	if err != nil {
		return ClassSessionResult{}, err
	}
	recording := SessionRecording{ID: SessionRecordingID(id), SessionID: current.ID, Position: 1, Title: input.Title, URL: input.URL, PublishedByUserID: input.ActorID, PublishedAt: now}
	if err := recording.Validate(); err != nil {
		return ClassSessionResult{}, err
	}
	storedSession, _, err := service.store.PublishSessionRecording(ctx, current, recording, input.ExpectedUpdatedAt, input.ActorID, assignmentRequired)
	if err != nil {
		return ClassSessionResult{}, service.storeFailure("publish session recording", err)
	}
	_, recordings, err := service.store.FindClassSession(ctx, current.ID)
	if err != nil {
		return ClassSessionResult{}, service.storeFailure("find published session recording", err)
	}
	return ClassSessionResult{Session: storedSession, Status: storedSession.Status(now), Recordings: recordings, Reschedules: []ClassSessionReschedule{}, CanManage: true}, nil
}

func (service *ClassSessionService) deliveryScope(ctx context.Context, courseID CourseID, weekID CurriculumWeekID) (Course, Cohort, CurriculumWeek, error) {
	course, err := service.store.FindCourse(ctx, courseID)
	if err != nil {
		return Course{}, Cohort{}, CurriculumWeek{}, service.storeFailure("find class session course", err)
	}
	if course.Status != CourseStatusPublished || course.PublishedCurriculumVersionID == nil {
		return Course{}, Cohort{}, CurriculumWeek{}, ErrClassSessionConflict
	}
	cohort, err := service.store.FindCohort(ctx, course.CohortID)
	if err != nil {
		return Course{}, Cohort{}, CurriculumWeek{}, service.storeFailure("find class session cohort", err)
	}
	if cohort.Status == CohortStatusCompleted || cohort.Status == CohortStatusCancelled {
		return Course{}, Cohort{}, CurriculumWeek{}, ErrClassSessionConflict
	}
	week, err := service.store.FindPublishedCurriculumWeek(ctx, course.ID, weekID)
	if err != nil {
		return Course{}, Cohort{}, CurriculumWeek{}, service.storeFailure("find published curriculum week", err)
	}
	if week.CurriculumVersionID != *course.PublishedCurriculumVersionID {
		return Course{}, Cohort{}, CurriculumWeek{}, ErrClassSessionConflict
	}
	return course, cohort, week, nil
}

func (service *ClassSessionService) authorizeManagement(ctx context.Context, actorID UserID, courseID CourseID, at time.Time) (bool, error) {
	if err := validateUserID("actor_id", actorID); err != nil {
		return false, err
	}
	if err := validateCourseID(courseID); err != nil {
		return false, err
	}
	admin, err := service.authorizer.HasPermission(ctx, actorID, PermissionCourseAdminister)
	if err != nil {
		return false, fmt.Errorf("%w: authorize course administration: %v", ErrClassSessionUnavailable, err)
	}
	if admin {
		return false, nil
	}
	manager, err := service.authorizer.HasPermission(ctx, actorID, PermissionSessionManage)
	if err != nil {
		return false, fmt.Errorf("%w: authorize session management: %v", ErrClassSessionUnavailable, err)
	}
	if !manager {
		return false, ErrClassSessionForbidden
	}
	assignment, err := service.store.FindActiveInstructorAssignment(ctx, courseID, actorID, at)
	if err != nil {
		if errors.Is(err, ErrActiveInstructorAssignmentNotFound) {
			return false, ErrClassSessionForbidden
		}
		return false, service.storeFailure("find active course instructor", err)
	}
	if !assignment.CanManage(courseID, actorID, at) {
		return false, ErrClassSessionForbidden
	}
	return true, nil
}

func (service *ClassSessionService) authorizeRead(ctx context.Context, actorID UserID, courseID CourseID, at time.Time) (bool, error) {
	assignmentRequired, err := service.authorizeManagement(ctx, actorID, courseID, at)
	if err == nil {
		_ = assignmentRequired
		return true, nil
	}
	if !errors.Is(err, ErrClassSessionForbidden) {
		return false, err
	}
	active, storeErr := service.store.HasActiveEnrollment(ctx, actorID, courseID)
	if storeErr != nil {
		return false, service.storeFailure("check class session enrollment", storeErr)
	}
	if !active {
		return false, ErrClassSessionForbidden
	}
	return false, nil
}

func (service *ClassSessionService) now() (time.Time, error) {
	if service == nil || service.store == nil || service.authorizer == nil || service.ids == nil || service.clock == nil {
		return time.Time{}, ErrClassSessionUnavailable
	}
	now := service.clock.Now().UTC()
	if now.IsZero() {
		return time.Time{}, ErrClassSessionUnavailable
	}
	return now, nil
}

func (service *ClassSessionService) newID(label string) (string, error) {
	id, err := service.ids.NewID()
	if err != nil || !isCanonicalUUID(id) {
		return "", fmt.Errorf("%w: %s", ErrAcademyIDGenerationFailed, label)
	}
	return id, nil
}

func (service *ClassSessionService) storeFailure(operation string, err error) error {
	if errors.Is(err, ErrClassSessionNotFound) || errors.Is(err, ErrCurriculumWeekNotFound) || errors.Is(err, ErrCourseNotFound) || errors.Is(err, ErrCohortNotFound) || errors.Is(err, ErrClassSessionForbidden) || errors.Is(err, ErrClassSessionConflict) || errors.Is(err, ErrConcurrentAdministrationUpdate) || errors.Is(err, ErrInvalidModel) {
		return err
	}
	return fmt.Errorf("%w: %s: %v", ErrClassSessionUnavailable, operation, err)
}

func validateSessionWithinCohort(startsAt, endsAt time.Time, cohort Cohort) error {
	if startsAt.Before(cohort.StartsAt) || endsAt.After(cohort.EndsAt) {
		return invalidField("class_session_window", "must fit within the cohort schedule")
	}
	return nil
}
