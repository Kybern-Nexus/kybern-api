package integration_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

func TestLegacySessionImportAgainstPostgreSQL(t *testing.T) {
	db := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	pool := db.OpenPool(t)
	base := time.Now().UTC().Add(-120 * 24 * time.Hour).Truncate(time.Microsecond)
	auth := setupAcademyAdministrationIdentity(t, ctx, pool, base)
	users := identity.NewUserRepository(pool)
	createWorkflowUserWithStatus(t, ctx, users, capstoneLearnerUserID, "historical-attendee@example.test", base, identity.UserStatusActive)
	cohort, course := createPublishedWorkflowCourse(t, ctx, pool, auth, base)
	clock := &mutableAcademyClock{now: cohort.ApplicationsOpenAt.Add(time.Minute)}
	service, err := academy.NewApplicationEnrollmentService(academy.NewPostgreSQLApplicationEnrollmentStore(pool), postgresWorkflowIdentity{users: users, authorization: auth}, &concurrentAcademyIDs{}, clock)
	if err != nil {
		t.Fatal(err)
	}
	submission, err := service.SubmitApplication(ctx, workflowSubmissionInput(capstoneLearnerUserID, cohort.ID, course.ID))
	if err != nil {
		t.Fatal(err)
	}
	clock.Advance(time.Minute)
	_, pending, err := service.ConfirmApplicationPayment(ctx, academy.ConfirmApplicationPaymentInput{ApplicationID: submission.Application.ID, BillingEventID: capstoneBillingEvent, PayerUserID: academy.UserID(capstoneLearnerUserID), PaidAt: clock.now})
	if err != nil {
		t.Fatal(err)
	}
	e := activateEnrollmentFixture(t, ctx, pool, pending, clock.now.Add(time.Minute))
	// These fixtures represent the existing end-of-cohort lifecycle, not an
	// import side effect. Historical loading must never reactivate either row.
	if _, err := pool.Exec(ctx, `UPDATE academy.enrollments SET status='completed',completed_at=$2,status_changed_at=$2,updated_at=$2 WHERE id=$1::uuid`, e.ID, cohort.EndsAt); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE academy.cohorts SET status='completed',updated_at=$2 WHERE id=$1::uuid`, cohort.ID, cohort.EndsAt); err != nil {
		t.Fatal(err)
	}
	starts := cohort.StartsAt.Add(time.Hour)
	s := academy.ClassSession{ID: "d5000000-0000-4000-8000-000000000001", CourseID: course.ID, CurriculumVersionID: *course.PublishedCurriculumVersionID, CurriculumWeekID: academy.CurriculumWeekID(workflowCurriculumWeekID), Title: "Original class", StartsAt: starts, EndsAt: starts.Add(time.Hour), CreatedByUserID: academy.UserID(academyLeadUserID), CreatedAt: starts.Add(-time.Hour), UpdatedAt: starts.Add(-time.Hour)}
	r := academy.SessionRecording{ID: "d5000000-0000-4000-8000-000000000002", SessionID: s.ID, Position: 1, Title: "Original recording", URL: "https://recordings.example.test/legacy", PublishedByUserID: academy.UserID(academyLeadUserID), PublishedAt: s.EndsAt}
	a := academy.AttendanceRecord{ID: "d5000000-0000-4000-8000-000000000003", SessionID: s.ID, EnrollmentID: e.ID, CourseID: course.ID, UserID: e.UserID, FirstJoinedAt: starts, LastJoinedAt: starts, CreatedAt: starts, UpdatedAt: starts}
	g := academy.LegacySessionGraph{SourceID: "12", Session: s, Recordings: []academy.SessionRecording{r}, Attendance: []academy.LegacyAttendanceEvidence{{SourceID: "17", Record: a}}, CutoverAt: time.Now().UTC().Add(-time.Minute), ImportedByUserID: academy.UserID(academyAdminUserID)}
	var events int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM shared.outbox_events`).Scan(&events); err != nil {
		t.Fatal(err)
	}
	rollback := errors.New("rollback entire graph")
	if err := pool.WithinTransaction(ctx, func(tx database.Transaction) error {
		if err := academy.ImportLegacySession(ctx, tx, g); err != nil {
			return err
		}
		return rollback
	}); !errors.Is(err, rollback) {
		t.Fatal(err)
	}
	var count int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM academy.class_sessions)+(SELECT count(*) FROM academy.legacy_session_receipts)+(SELECT count(*) FROM academy.attendance_records)`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("partial rollback: %d %v", count, err)
	}
	if err := pool.WithinTransaction(ctx, func(tx database.Transaction) error { return academy.ImportLegacySession(ctx, tx, g) }); err != nil {
		t.Fatal(err)
	}
	if err := pool.WithinTransaction(ctx, func(tx database.Transaction) error {
		ok, err := academy.InspectLegacySession(ctx, tx, g)
		if err == nil && !ok {
			return errors.New("history mismatch")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := pool.WithinTransaction(ctx, func(tx database.Transaction) error { return academy.ImportLegacySession(ctx, tx, g) }); err == nil {
		t.Fatal("duplicate graph adopted existing records")
	}
	history := academy.NewLearningHistoryService(pool)
	page, err := history.Mine(ctx, e.UserID, e.ID, 20, 0)
	if err != nil || len(page.Items) != 1 || len(page.Items[0].Recordings) != 1 || page.Items[0].FirstJoinedAt == nil || !page.Items[0].FirstJoinedAt.Equal(starts) {
		t.Fatalf("completed learner history: %+v %v", page, err)
	}
	if _, err := history.Mine(ctx, academy.UserID(academyAdminUserID), e.ID, 20, 0); !errors.Is(err, academy.ErrEnrollmentNotFound) {
		t.Fatalf("another user read private history: %v", err)
	}
	page, err = history.Mine(ctx, e.UserID, e.ID, 20, 1)
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("history pagination: %+v %v", page, err)
	}
	for name, sql := range map[string]string{
		"receipt update":                        `UPDATE academy.legacy_session_receipts SET source_id='99'`,
		"receipt delete":                        `DELETE FROM academy.legacy_attendance_receipts`,
		"live session in completed cohort":      `INSERT INTO academy.class_sessions SELECT 'd5000000-0000-4000-8000-000000000004'::uuid,course_id,curriculum_version_id,curriculum_week_id,title,'https://meeting.example.test/live',starts_at,ends_at,created_by_user_id,cancelled_at,cancellation_reason,created_at,updated_at FROM academy.class_sessions`,
		"live attendance for completed learner": `INSERT INTO academy.attendance_records SELECT 'd5000000-0000-4000-8000-000000000005'::uuid,session_id,enrollment_id,course_id,user_id,first_joined_at,last_joined_at,created_at,updated_at FROM academy.attendance_records`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := pool.Exec(ctx, sql); err == nil {
				t.Fatal("unsafe mutation accepted")
			}
		})
	}
	var unchanged bool
	if err := pool.QueryRow(ctx, `SELECT e.status='completed' AND h.status='completed' AND (SELECT count(*) FROM shared.outbox_events)=$2 FROM academy.enrollments e JOIN academy.cohorts h ON h.id=e.cohort_id WHERE e.id=$1::uuid`, e.ID, events).Scan(&unchanged); err != nil || !unchanged {
		t.Fatalf("import changed lifecycle or emitted notifications: %v", err)
	}
	// Use an ordinary enrollment for this access-gate fixture. A historical
	// full-payment receipt correctly forbids manufacturing a later payment lock.
	if err := pool.WithinTransaction(ctx, func(tx database.Transaction) error {
		if _, err := tx.Exec(ctx, `INSERT INTO academy.enrollment_payment_locks(id,enrollment_id,installment_id,locked_at,created_at,updated_at) VALUES('d5000000-0000-4000-8000-000000000099',$1::uuid,'d5000000-0000-4000-8000-000000000098',now(),now(),now())`, e.ID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE academy.enrollments SET payment_lock_id='d5000000-0000-4000-8000-000000000099' WHERE id=$1::uuid`, e.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := history.Assignments(ctx, e.UserID, e.ID, 20, 0); !errors.Is(err, academy.ErrEnrollmentNotFound) {
		t.Fatalf("payment-locked assignment history exposed: %v", err)
	}
}
