package academy

import (
	"context"
	"errors"
	"testing"
	"time"
)

const testAttendanceRecordID AttendanceRecordID = "44000000-0000-4000-8000-000000000004"

func TestAttendanceRecordRequiresExactActiveEnrollmentAndJoinWindow(t *testing.T) {
	now := testAcademyTime()
	enrollment := activeAttendanceEnrollment(t, now)
	session := attendanceClassSession(t, enrollment)
	joinedAt := session.StartsAt.Add(-AttendanceEarlyJoinWindow)
	record, err := NewAttendanceRecord(testAttendanceRecordID, session, enrollment, joinedAt)
	if err != nil || !record.FirstJoinedAt.Equal(joinedAt) || !record.LastJoinedAt.Equal(joinedAt) {
		t.Fatalf("NewAttendanceRecord() = %+v, %v", record, err)
	}

	wrongCourse := enrollment
	wrongCourse.CourseID = testOtherCourseID
	if _, err := NewAttendanceRecord(testAttendanceRecordID, session, wrongCourse, joinedAt); !errors.Is(err, ErrAttendanceForbidden) {
		t.Fatalf("wrong-course error = %v", err)
	}
	if _, err := NewAttendanceRecord(testAttendanceRecordID, session, enrollment, joinedAt.Add(-time.Second)); !errors.Is(err, ErrAttendanceConflict) {
		t.Fatalf("early join error = %v", err)
	}
	if _, err := NewAttendanceRecord(testAttendanceRecordID, session, enrollment, session.EndsAt); !errors.Is(err, ErrAttendanceConflict) {
		t.Fatalf("ended join error = %v", err)
	}
}

func TestAttendanceServiceJoinIsUniqueAndPreservesFirstJoin(t *testing.T) {
	now := testAcademyTime()
	stub := newAttendanceStoreStub(t, now)
	clock := administrationClockStub{now: stub.session.StartsAt.Add(-5 * time.Minute)}
	service, err := NewAttendanceService(stub, &administrationAuthorizerStub{}, &academyIDGeneratorStub{ids: []string{string(testAttendanceRecordID), "45000000-0000-4000-8000-000000000005"}}, clock)
	if err != nil {
		t.Fatalf("NewAttendanceService() error = %v", err)
	}

	first, err := service.Join(context.Background(), testApplicantID, stub.session.ID)
	if err != nil || !first.Recorded || first.MeetingURL != stub.session.MeetingURL || stub.joinCalls != 1 {
		t.Fatalf("first Join() = %+v, %v; calls=%d", first, err, stub.joinCalls)
	}
	service.clock = administrationClockStub{now: stub.session.StartsAt.Add(10 * time.Minute)}
	second, err := service.Join(context.Background(), testApplicantID, stub.session.ID)
	if err != nil || second.Recorded || second.Attendance.ID != first.Attendance.ID ||
		!second.Attendance.FirstJoinedAt.Equal(first.Attendance.FirstJoinedAt) ||
		!second.Attendance.LastJoinedAt.After(first.Attendance.LastJoinedAt) {
		t.Fatalf("repeat Join() = %+v, %v", second, err)
	}
}

func TestAttendanceServiceRejectsInactiveOrOutOfWindowJoin(t *testing.T) {
	now := testAcademyTime()
	stub := newAttendanceStoreStub(t, now)
	service, err := NewAttendanceService(stub, &administrationAuthorizerStub{}, &academyIDGeneratorStub{ids: []string{string(testAttendanceRecordID)}}, administrationClockStub{now: stub.session.StartsAt.Add(-AttendanceEarlyJoinWindow - time.Second)})
	if err != nil {
		t.Fatalf("NewAttendanceService() error = %v", err)
	}
	if _, err := service.Join(context.Background(), testApplicantID, stub.session.ID); !errors.Is(err, ErrAttendanceConflict) || stub.joinCalls != 0 {
		t.Fatalf("early Join() error=%v calls=%d", err, stub.joinCalls)
	}
	stub.enrollment.Status = EnrollmentStatusSuspended
	stub.enrollment.SuspendedAt = &stub.session.StartsAt
	stub.enrollment.SuspensionReason = "Billing hold."
	stub.enrollment.UpdatedAt = stub.session.StartsAt
	stub.enrollment.StatusChangedAt = stub.session.StartsAt
	service.clock = administrationClockStub{now: stub.session.StartsAt}
	if _, err := service.Join(context.Background(), testApplicantID, stub.session.ID); !errors.Is(err, ErrAttendanceForbidden) || stub.joinCalls != 0 {
		t.Fatalf("inactive Join() error=%v calls=%d", err, stub.joinCalls)
	}
}

func TestAttendanceServiceRejectsPaymentLockedLearner(t *testing.T) {
	now := testAcademyTime()
	stub := newAttendanceStoreStub(t, now)
	lockID := EnrollmentPaymentLockID("46000000-0000-4000-8000-000000000006")
	stub.enrollment.PaymentLockID = &lockID
	service, err := NewAttendanceService(stub, &administrationAuthorizerStub{}, &academyIDGeneratorStub{ids: []string{string(testAttendanceRecordID)}}, administrationClockStub{now: stub.session.StartsAt})
	if err != nil {
		t.Fatalf("NewAttendanceService() error = %v", err)
	}
	if _, err := service.Join(context.Background(), testApplicantID, stub.session.ID); !errors.Is(err, ErrAttendanceForbidden) || stub.joinCalls != 0 {
		t.Fatalf("locked Join() error=%v calls=%d", err, stub.joinCalls)
	}
	if _, err := service.History(context.Background(), testApplicantID, stub.session.CourseID, 20, 0); !errors.Is(err, ErrAttendanceForbidden) {
		t.Fatalf("locked History() error=%v", err)
	}
}

func TestAttendanceHistoryUsesUnrecordedRatherThanAbsent(t *testing.T) {
	now := testAcademyTime()
	stub := newAttendanceStoreStub(t, now)
	stub.history = []AttendanceHistoryItem{{Session: stub.session, Evidence: AttendanceEvidenceUnrecorded}}
	service, err := NewAttendanceService(stub, &administrationAuthorizerStub{}, &academyIDGeneratorStub{}, administrationClockStub{now: stub.session.StartsAt.Add(time.Minute)})
	if err != nil {
		t.Fatalf("NewAttendanceService() error = %v", err)
	}
	history, err := service.History(context.Background(), testApplicantID, stub.session.CourseID, 20, 0)
	if err != nil || history.Total != 1 || len(history.Items) != 1 || history.Items[0].Evidence != AttendanceEvidenceUnrecorded {
		t.Fatalf("History() = %+v, %v", history, err)
	}
	stub.enrollment.Status = EnrollmentStatusSuspended
	stub.enrollment.SuspendedAt = &stub.session.StartsAt
	stub.enrollment.SuspensionReason = "Policy hold."
	stub.enrollment.StatusChangedAt = stub.session.StartsAt
	stub.enrollment.UpdatedAt = stub.session.StartsAt
	if _, err := service.History(context.Background(), testApplicantID, stub.session.CourseID, 20, 0); !errors.Is(err, ErrAttendanceForbidden) {
		t.Fatalf("suspended History() error = %v", err)
	}
}

func TestAttendanceRosterRequiresExactCourseManager(t *testing.T) {
	now := testAcademyTime()
	stub := newAttendanceStoreStub(t, now)
	authorizer := &administrationAuthorizerStub{decisions: map[string]bool{
		permissionDecisionKey(testInstructorID, PermissionSessionManage): true,
	}}
	service, err := NewAttendanceService(stub, authorizer, &academyIDGeneratorStub{}, administrationClockStub{now: stub.session.StartsAt})
	if err != nil {
		t.Fatalf("NewAttendanceService() error = %v", err)
	}
	page, err := service.ListSession(context.Background(), testInstructorID, stub.session.ID, 20, 0)
	if err != nil || page.Total != 1 || len(page.Items) != 1 {
		t.Fatalf("ListSession() = %+v, %v", page, err)
	}
	authorizer.decisions = map[string]bool{}
	if _, err := service.ListSession(context.Background(), testApplicantID, stub.session.ID, 20, 0); !errors.Is(err, ErrAttendanceForbidden) {
		t.Fatalf("learner roster error = %v", err)
	}
}

type attendanceStoreStub struct {
	session    ClassSession
	enrollment Enrollment
	assignment CourseInstructorAssignment
	record     *AttendanceRecord
	history    []AttendanceHistoryItem
	entries    []AttendanceEntry
	joinCalls  int
}

func newAttendanceStoreStub(t *testing.T, now time.Time) *attendanceStoreStub {
	t.Helper()
	enrollment := activeAttendanceEnrollment(t, now)
	session := attendanceClassSession(t, enrollment)
	record, err := NewAttendanceRecord(testAttendanceRecordID, session, enrollment, session.StartsAt.Add(-5*time.Minute))
	if err != nil {
		t.Fatalf("NewAttendanceRecord() error = %v", err)
	}
	return &attendanceStoreStub{
		session: session, enrollment: enrollment,
		assignment: newTestInstructorAssignment(t, session.CourseID, testInstructorAssignment),
		entries:    []AttendanceEntry{{Record: record, FirstName: "Ada", LastName: "Lovelace"}},
	}
}

func activeAttendanceEnrollment(t *testing.T, now time.Time) Enrollment {
	t.Helper()
	_ = now
	enrollment := newTestEnrollment(t)
	if err := enrollment.Activate(enrollment.UpdatedAt.Add(time.Minute)); err != nil {
		t.Fatalf("Activate() error = %v", err)
	}
	return enrollment
}

func attendanceClassSession(t *testing.T, enrollment Enrollment) ClassSession {
	t.Helper()
	createdAt := enrollment.UpdatedAt
	session, err := NewClassSession(
		testClassSessionID, enrollment.CourseID, testCurriculumVersionID,
		"31000000-0000-4000-8000-000000000001", "Platform foundations",
		"https://meet.example.test/foundations", createdAt.Add(time.Hour),
		createdAt.Add(3*time.Hour), testInstructorID, createdAt,
	)
	if err != nil {
		t.Fatalf("NewClassSession() error = %v", err)
	}
	return session
}

func (stub *attendanceStoreStub) FindClassSession(context.Context, ClassSessionID) (ClassSession, []SessionRecording, error) {
	return stub.session, []SessionRecording{}, nil
}
func (stub *attendanceStoreStub) FindAttendanceEnrollment(context.Context, UserID, CourseID) (Enrollment, error) {
	return stub.enrollment, nil
}
func (stub *attendanceStoreStub) FindActiveInstructorAssignment(context.Context, CourseID, UserID, time.Time) (CourseInstructorAssignment, error) {
	return stub.assignment, nil
}
func (stub *attendanceStoreStub) RecordAttendanceJoin(_ context.Context, _ ClassSessionID, _ EnrollmentID, id AttendanceRecordID, at time.Time) (ClassSession, AttendanceRecord, bool, error) {
	stub.joinCalls++
	if stub.record == nil {
		record, err := NewAttendanceRecord(id, stub.session, stub.enrollment, at)
		if err != nil {
			return ClassSession{}, AttendanceRecord{}, false, err
		}
		stub.record = &record
		return stub.session, record, true, nil
	}
	if at.After(stub.record.LastJoinedAt) {
		stub.record.LastJoinedAt, stub.record.UpdatedAt = at, at
	}
	return stub.session, *stub.record, false, nil
}
func (stub *attendanceStoreStub) ListLearnerAttendance(context.Context, Enrollment, time.Time, int, int) ([]AttendanceHistoryItem, int, error) {
	return stub.history, len(stub.history), nil
}
func (stub *attendanceStoreStub) ListSessionAttendance(context.Context, ClassSessionID, int, int) ([]AttendanceEntry, int, error) {
	return stub.entries, len(stub.entries), nil
}
