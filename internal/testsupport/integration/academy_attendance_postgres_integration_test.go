package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

const (
	attendanceLearnerUserID identity.UserID        = "91000000-0000-4000-8000-000000000001"
	attendanceBillingEvent  academy.BillingEventID = "92000000-0000-4000-8000-000000000002"
	attendanceSessionID                            = "93000000-0000-4000-8000-000000000003"
	attendanceRecordID                             = "94000000-0000-4000-8000-000000000004"
	attendanceRescheduleID                         = "95000000-0000-4000-8000-000000000005"
)

func TestAcademyAttendanceAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool := testDatabase.OpenPool(t)
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	authorization := setupAcademyAdministrationIdentity(t, ctx, pool, base)
	users := identity.NewUserRepository(pool)
	createWorkflowUserWithStatus(t, ctx, users, attendanceLearnerUserID, "attendance-learner@example.com", base.Add(time.Millisecond), identity.UserStatusActive)
	cohort, course := createPublishedWorkflowCourse(t, ctx, pool, authorization, base)

	applicationClock := &mutableAcademyClock{now: cohort.ApplicationsOpenAt.Add(time.Minute)}
	applications, err := academy.NewApplicationEnrollmentService(
		academy.NewPostgreSQLApplicationEnrollmentStore(pool),
		postgresWorkflowIdentity{users: users, authorization: authorization},
		&concurrentAcademyIDs{}, applicationClock,
	)
	if err != nil {
		t.Fatalf("NewApplicationEnrollmentService(): %v", err)
	}
	submission, err := applications.SubmitApplication(ctx, workflowSubmissionInput(attendanceLearnerUserID, cohort.ID, course.ID))
	if err != nil {
		t.Fatalf("SubmitApplication(): %v", err)
	}
	applicationClock.Advance(time.Minute)
	_, pending, err := applications.ConfirmApplicationPayment(ctx, academy.ConfirmApplicationPaymentInput{
		ApplicationID: submission.Application.ID, BillingEventID: attendanceBillingEvent,
		PayerUserID: academy.UserID(attendanceLearnerUserID), PaidAt: applicationClock.now,
	})
	if err != nil {
		t.Fatalf("ConfirmApplicationPayment(): %v", err)
	}
	active := activateEnrollmentFixture(t, ctx, pool, pending, applicationClock.now.Add(time.Minute))

	sessionClock := &mutableAcademyClock{now: active.UpdatedAt.Add(time.Minute)}
	sessions, err := academy.NewClassSessionService(
		academy.NewPostgreSQLClassSessionStore(pool), identityAcademyAuthorizer{service: authorization},
		&sequenceAcademyIDs{ids: []string{attendanceSessionID, attendanceRescheduleID}}, sessionClock,
	)
	if err != nil {
		t.Fatalf("NewClassSessionService(): %v", err)
	}
	startsAt := cohort.StartsAt.Add(24 * time.Hour)
	created, err := sessions.Create(ctx, academy.CreateClassSessionInput{
		ActorID: academy.UserID(academyLeadUserID), CourseID: course.ID,
		CurriculumWeekID: academy.CurriculumWeekID(workflowCurriculumWeekID),
		Title:            "Attendance foundations", MeetingURL: "https://meet.example.test/attendance?token=private",
		StartsAt: startsAt, EndsAt: startsAt.Add(2 * time.Hour),
	})
	if err != nil {
		t.Fatalf("Create class session: %v", err)
	}

	attendanceClock := &mutableAcademyClock{now: startsAt.Add(-academy.AttendanceEarlyJoinWindow - time.Second)}
	attendance, err := academy.NewAttendanceService(
		academy.NewPostgreSQLAttendanceStore(pool), identityAcademyAuthorizer{service: authorization},
		&sequenceAcademyIDs{ids: []string{attendanceRecordID}}, attendanceClock,
	)
	if err != nil {
		t.Fatalf("NewAttendanceService(): %v", err)
	}
	if _, err := attendance.Join(ctx, academy.UserID(attendanceLearnerUserID), created.Session.ID); !errors.Is(err, academy.ErrAttendanceConflict) {
		t.Fatalf("early attendance error = %v", err)
	}
	attendanceClock.now = startsAt.Add(-5 * time.Minute)
	joined, err := attendance.Join(ctx, academy.UserID(attendanceLearnerUserID), created.Session.ID)
	if err != nil || !joined.Recorded || joined.MeetingURL != created.Session.MeetingURL {
		t.Fatalf("first attendance join = %+v, %v", joined, err)
	}

	attendanceClock.now = startsAt.Add(10 * time.Minute)
	service := mustPostgreSQLAttendanceService(t, pool, authorization, attendanceClock)
	const workers = 4
	var wait sync.WaitGroup
	errorsByWorker := make(chan error, workers)
	for range workers {
		wait.Add(1)
		go func() {
			defer wait.Done()
			result, joinErr := service.Join(ctx, academy.UserID(attendanceLearnerUserID), created.Session.ID)
			if joinErr == nil && (result.Recorded || result.Attendance.ID != joined.Attendance.ID || !result.Attendance.FirstJoinedAt.Equal(joined.Attendance.FirstJoinedAt)) {
				joinErr = errors.New("repeat join changed unique attendance identity or first join")
			}
			errorsByWorker <- joinErr
		}()
	}
	wait.Wait()
	close(errorsByWorker)
	for joinErr := range errorsByWorker {
		if joinErr != nil {
			t.Fatalf("concurrent repeat join: %v", joinErr)
		}
	}
	sessionClock.now = startsAt.Add(-time.Minute)
	_, err = sessions.Reschedule(ctx, academy.RescheduleClassSessionInput{
		ActorID: academy.UserID(academyLeadUserID), SessionID: created.Session.ID,
		ExpectedUpdatedAt: created.Session.UpdatedAt,
		StartsAt:          startsAt.Add(time.Hour), EndsAt: startsAt.Add(3 * time.Hour),
		Reason: "Attempted after learners entered the room.",
	})
	if !errors.Is(err, academy.ErrClassSessionConflict) {
		t.Fatalf("attended session reschedule error = %v", err)
	}

	history, err := service.History(ctx, academy.UserID(attendanceLearnerUserID), course.ID, 20, 0)
	if err != nil || history.Total != 1 || len(history.Items) != 1 || history.Items[0].Evidence != academy.AttendanceEvidenceRecorded || history.Items[0].Record == nil {
		t.Fatalf("attendance history = %+v, %v", history, err)
	}
	roster, err := service.ListSession(ctx, academy.UserID(academyLeadUserID), created.Session.ID, 20, 0)
	if err != nil || roster.Total != 1 || len(roster.Items) != 1 || roster.Items[0].FirstName != "Ada" || roster.Items[0].LastName != "Okafor" {
		t.Fatalf("attendance roster = %+v, %v", roster, err)
	}
	if _, err := service.Join(ctx, academy.UserID(academyDeniedUserID), created.Session.ID); !errors.Is(err, academy.ErrAttendanceForbidden) {
		t.Fatalf("unenrolled join error = %v", err)
	}

	if _, err := pool.Exec(ctx, `DELETE FROM academy.application_profiles WHERE application_id=(SELECT application_id FROM academy.enrollments WHERE id=$1::uuid)`, joined.Attendance.EnrollmentID); err != nil {
		t.Fatal(err)
	}
	roster, err = service.ListSession(ctx, academy.UserID(academyLeadUserID), created.Session.ID, 20, 0)
	if err != nil || roster.Total != 1 || len(roster.Items) != 1 || roster.Items[0].FirstName != "" {
		t.Fatalf("profile-independent attendance = %+v, %v", roster, err)
	}
	assertAttendanceDatabaseInvariants(t, ctx, pool, joined.Attendance)
	assertAttendanceEventPrivacy(t, ctx, pool, joined.Attendance)
}

func mustPostgreSQLAttendanceService(t *testing.T, pool academy.AdministrationDatabase, authorization *identity.AuthorizationService, clock *mutableAcademyClock) *academy.AttendanceService {
	t.Helper()
	service, err := academy.NewAttendanceService(
		academy.NewPostgreSQLAttendanceStore(pool), identityAcademyAuthorizer{service: authorization},
		&concurrentAcademyIDs{}, clock,
	)
	if err != nil {
		t.Fatalf("NewAttendanceService(): %v", err)
	}
	return service
}

func assertAttendanceDatabaseInvariants(t *testing.T, ctx context.Context, pool academy.AdministrationDatabase, record academy.AttendanceRecord) {
	t.Helper()
	var count int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM academy.attendance_records WHERE session_id=$1::uuid AND enrollment_id=$2::uuid`, record.SessionID, record.EnrollmentID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("unique attendance count = %d, %v", count, err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM academy.class_session_reschedules WHERE session_id=$1::uuid`, record.SessionID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("rolled-back attended reschedule count = %d, %v", count, err)
	}
	_, err := pool.Exec(ctx, `UPDATE academy.attendance_records SET first_joined_at=first_joined_at + INTERVAL '1 second' WHERE id=$1::uuid`, record.ID)
	assertDatabaseConstraint(t, err, "mutable first join")
	_, err = pool.Exec(ctx, `DELETE FROM academy.attendance_records WHERE id=$1::uuid`, record.ID)
	assertDatabaseConstraint(t, err, "deleted attendance evidence")
	_, err = pool.Exec(ctx, `
		UPDATE academy.attendance_records AS attendance
		SET last_joined_at=session.ends_at, updated_at=session.ends_at
		FROM academy.class_sessions AS session
		WHERE attendance.id=$1::uuid AND session.id=attendance.session_id`, record.ID)
	assertDatabaseConstraint(t, err, "join at ended boundary")
}

func assertAttendanceEventPrivacy(t *testing.T, ctx context.Context, pool academy.AdministrationDatabase, record academy.AttendanceRecord) {
	t.Helper()
	rows, err := pool.Query(ctx, `SELECT event_type,payload FROM shared.outbox_events WHERE subject=$1`, record.ID)
	if err != nil {
		t.Fatalf("query attendance events: %v", err)
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		count++
		var eventType string
		var payload []byte
		if err := rows.Scan(&eventType, &payload); err != nil {
			t.Fatalf("scan attendance event: %v", err)
		}
		if eventType != academy.AcademyAttendanceRecordedEventType {
			t.Errorf("attendance event type = %s", eventType)
		}
		encoded := string(payload)
		if strings.Contains(encoded, "meet.example") || strings.Contains(encoded, "Ada") || strings.Contains(encoded, "Okafor") {
			t.Errorf("attendance event leaks protected content: %s", encoded)
		}
		var decoded map[string]any
		if err := json.Unmarshal(payload, &decoded); err != nil || decoded["attendanceRecordId"] != string(record.ID) || decoded["enrollmentId"] != string(record.EnrollmentID) {
			t.Errorf("attendance event payload = %#v, %v", decoded, err)
		}
	}
	if count != 1 {
		t.Fatalf("attendance event count = %d, want 1", count)
	}
}
