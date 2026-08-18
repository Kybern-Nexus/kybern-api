package academy

import (
	"context"
	"errors"
	"testing"
	"time"
)

const (
	testClassSessionID   ClassSessionID = "41000000-0000-4000-8000-000000000001"
	testSessionChangeID  string         = "42000000-0000-4000-8000-000000000002"
	testSessionRecording string         = "43000000-0000-4000-8000-000000000003"
)

func TestClassSessionDerivesLifecycleWithoutPersistedClockState(t *testing.T) {
	now := testAcademyTime()
	session := validClassSession(t, now)
	if got := session.Status(session.StartsAt.Add(-time.Second)); got != ClassSessionStatusScheduled {
		t.Fatalf("status before start = %s", got)
	}
	if got := session.Status(session.StartsAt); got != ClassSessionStatusLive {
		t.Fatalf("status at start = %s", got)
	}
	if got := session.Status(session.EndsAt); got != ClassSessionStatusCompleted {
		t.Fatalf("status at end = %s", got)
	}
	cancelled, err := session.Cancel("Instructor unavailable.", session.StartsAt.Add(time.Minute))
	if err != nil || cancelled.Status(session.StartsAt.Add(time.Minute)) != ClassSessionStatusCancelled {
		t.Fatalf("Cancel() = %+v, %v", cancelled, err)
	}
}

func TestClassSessionRejectsUnsafeURLsAndInvalidWindows(t *testing.T) {
	now := testAcademyTime()
	_, err := NewClassSession(testClassSessionID, testCourseID, testCurriculumVersionID,
		"31000000-0000-4000-8000-000000000001", "Foundations", "http://meet.example.test/room",
		now.Add(time.Hour), now.Add(2*time.Hour), testInstructorID, now)
	if !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("unsafe URL error = %v", err)
	}
	_, err = NewClassSession(testClassSessionID, testCourseID, testCurriculumVersionID,
		"31000000-0000-4000-8000-000000000001", "Foundations", "https://meet.example.test/room",
		now.Add(time.Hour), now.Add(time.Hour+5*time.Minute), testInstructorID, now)
	if !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("short window error = %v", err)
	}
}

func TestClassSessionServiceInstructorLifecycleAndLearnerRead(t *testing.T) {
	now := testAcademyTime()
	store := newClassSessionStoreStub(t, now)
	authorizer := &administrationAuthorizerStub{decisions: map[string]bool{
		permissionDecisionKey(testInstructorID, PermissionSessionManage): true,
	}}
	service, err := NewClassSessionService(store, authorizer,
		&academyIDGeneratorStub{ids: []string{string(testClassSessionID), testSessionChangeID, testSessionRecording}},
		administrationClockStub{now: now})
	if err != nil {
		t.Fatalf("NewClassSessionService() error = %v", err)
	}
	created, err := service.Create(context.Background(), CreateClassSessionInput{
		ActorID: testInstructorID, CourseID: store.course.ID, CurriculumWeekID: store.week.ID,
		Title: "Platform foundations", MeetingURL: "https://meet.example.test/foundations?pwd=safe",
		StartsAt: now.Add(24 * time.Hour), EndsAt: now.Add(26 * time.Hour),
	})
	if err != nil || store.createCalls != 1 || !store.requireAssignment {
		t.Fatalf("Create() = %+v, %v; calls=%d assignment=%t", created, err, store.createCalls, store.requireAssignment)
	}
	store.session = created.Session
	service.clock = administrationClockStub{now: now.Add(time.Hour)}
	rescheduled, err := service.Reschedule(context.Background(), RescheduleClassSessionInput{
		ActorID: testInstructorID, SessionID: created.Session.ID,
		ExpectedUpdatedAt: created.Session.UpdatedAt, StartsAt: now.Add(48 * time.Hour),
		EndsAt: now.Add(50 * time.Hour), Reason: "Guest availability changed.",
	})
	if err != nil || store.rescheduleCalls != 1 || len(rescheduled.Reschedules) != 1 {
		t.Fatalf("Reschedule() = %+v, %v; calls=%d", rescheduled, err, store.rescheduleCalls)
	}
	store.session = rescheduled.Session
	store.activeEnrollment = true
	authorizer.decisions = map[string]bool{}
	learner, err := service.Get(context.Background(), testApplicantID, store.session.ID)
	if err != nil || learner.CanManage || len(learner.Reschedules) != 0 {
		t.Fatalf("Get(learner) = %+v, %v", learner, err)
	}
	store.activeEnrollment = false
	if _, err := service.Get(context.Background(), testApplicantID, store.session.ID); !errors.Is(err, ErrClassSessionForbidden) {
		t.Fatalf("Get(non-enrolled) error = %v", err)
	}
}

func TestClassSessionServiceRecordingRequiresStartedSession(t *testing.T) {
	now := testAcademyTime()
	store := newClassSessionStoreStub(t, now)
	store.session = validClassSession(t, now)
	authorizer := &administrationAuthorizerStub{decisions: map[string]bool{
		permissionDecisionKey(testInstructorID, PermissionSessionManage): true,
	}}
	service, err := NewClassSessionService(store, authorizer,
		&academyIDGeneratorStub{ids: []string{testSessionRecording}},
		administrationClockStub{now: store.session.StartsAt.Add(-time.Second)})
	if err != nil {
		t.Fatalf("NewClassSessionService() error = %v", err)
	}
	input := PublishSessionRecordingInput{ActorID: testInstructorID, SessionID: store.session.ID, ExpectedUpdatedAt: store.session.UpdatedAt, Title: "Class recording", URL: "https://video.example.test/recording"}
	if _, err := service.PublishRecording(context.Background(), input); !errors.Is(err, ErrClassSessionConflict) {
		t.Fatalf("PublishRecording(before start) error = %v", err)
	}
	service.clock = administrationClockStub{now: store.session.StartsAt.Add(time.Minute)}
	result, err := service.PublishRecording(context.Background(), input)
	if err != nil || store.recordingCalls != 1 || len(result.Recordings) != 1 {
		t.Fatalf("PublishRecording() = %+v, %v; calls=%d", result, err, store.recordingCalls)
	}
}

type classSessionStoreStub struct {
	course            Course
	cohort            Cohort
	week              CurriculumWeek
	assignment        CourseInstructorAssignment
	session           ClassSession
	recordings        []SessionRecording
	reschedules       []ClassSessionReschedule
	activeEnrollment  bool
	requireAssignment bool
	createCalls       int
	rescheduleCalls   int
	recordingCalls    int
}

func newClassSessionStoreStub(t *testing.T, now time.Time) *classSessionStoreStub {
	t.Helper()
	versionID := testCurriculumVersionID
	return &classSessionStoreStub{
		course:     Course{ID: testCourseID, CohortID: testCohortID, Status: CourseStatusPublished, PublishedCurriculumVersionID: &versionID},
		cohort:     Cohort{ID: testCohortID, StartsAt: now.Add(12 * time.Hour), EndsAt: now.Add(90 * 24 * time.Hour)},
		week:       CurriculumWeek{ID: "31000000-0000-4000-8000-000000000001", CurriculumVersionID: versionID, Position: 1, Title: "Foundations", Materials: []CurriculumMaterial{}, CreatedAt: now, UpdatedAt: now},
		assignment: newTestInstructorAssignment(t, testCourseID, testInstructorAssignment),
		recordings: []SessionRecording{}, reschedules: []ClassSessionReschedule{},
	}
}

func (stub *classSessionStoreStub) FindCourse(context.Context, CourseID) (Course, error) {
	return stub.course, nil
}
func (stub *classSessionStoreStub) FindCohort(context.Context, CohortID) (Cohort, error) {
	return stub.cohort, nil
}
func (stub *classSessionStoreStub) FindPublishedCurriculumWeek(context.Context, CourseID, CurriculumWeekID) (CurriculumWeek, error) {
	return stub.week, nil
}
func (stub *classSessionStoreStub) FindActiveInstructorAssignment(context.Context, CourseID, UserID, time.Time) (CourseInstructorAssignment, error) {
	return stub.assignment, nil
}
func (stub *classSessionStoreStub) HasActiveEnrollment(context.Context, UserID, CourseID) (bool, error) {
	return stub.activeEnrollment, nil
}
func (stub *classSessionStoreStub) CreateClassSession(_ context.Context, session ClassSession, _ UserID, required bool) (ClassSession, error) {
	stub.createCalls++
	stub.requireAssignment = required
	stub.session = session
	return session, nil
}
func (stub *classSessionStoreStub) FindClassSession(context.Context, ClassSessionID) (ClassSession, []SessionRecording, error) {
	return stub.session, stub.recordings, nil
}
func (stub *classSessionStoreStub) ListClassSessions(context.Context, CourseID, int, int) ([]ClassSession, map[ClassSessionID][]SessionRecording, int, error) {
	return []ClassSession{stub.session}, map[ClassSessionID][]SessionRecording{stub.session.ID: stub.recordings}, 1, nil
}
func (stub *classSessionStoreStub) ListClassSessionReschedules(context.Context, ClassSessionID) ([]ClassSessionReschedule, error) {
	return stub.reschedules, nil
}
func (stub *classSessionStoreStub) RescheduleClassSession(_ context.Context, session ClassSession, change ClassSessionReschedule, _ time.Time, _ UserID, required bool) (ClassSession, error) {
	stub.rescheduleCalls++
	stub.requireAssignment = required
	stub.session = session
	stub.reschedules = append(stub.reschedules, change)
	return session, nil
}
func (stub *classSessionStoreStub) CancelClassSession(_ context.Context, session ClassSession, _ time.Time, _ UserID, required bool) (ClassSession, error) {
	stub.requireAssignment = required
	stub.session = session
	return session, nil
}
func (stub *classSessionStoreStub) PublishSessionRecording(_ context.Context, session ClassSession, recording SessionRecording, _ time.Time, _ UserID, required bool) (ClassSession, SessionRecording, error) {
	stub.recordingCalls++
	stub.requireAssignment = required
	recording.Position = len(stub.recordings) + 1
	session.UpdatedAt = recording.PublishedAt
	stub.session = session
	stub.recordings = append(stub.recordings, recording)
	return session, recording, nil
}

func validClassSession(t *testing.T, now time.Time) ClassSession {
	t.Helper()
	session, err := NewClassSession(testClassSessionID, testCourseID, testCurriculumVersionID,
		"31000000-0000-4000-8000-000000000001", "Platform foundations", "https://meet.example.test/foundations",
		now.Add(time.Hour), now.Add(3*time.Hour), testInstructorID, now)
	if err != nil {
		t.Fatalf("NewClassSession() error = %v", err)
	}
	return session
}
