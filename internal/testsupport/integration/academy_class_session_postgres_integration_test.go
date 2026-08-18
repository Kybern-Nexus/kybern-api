package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

const (
	academyIntegrationSessionID          = "51000000-0000-4000-8000-000000000001"
	academyIntegrationRescheduleID       = "52000000-0000-4000-8000-000000000002"
	academyIntegrationStaleID            = "52100000-0000-4000-8000-000000000002"
	academyIntegrationRecordingID        = "53000000-0000-4000-8000-000000000003"
	academyIntegrationInvalidRecordingID = "53100000-0000-4000-8000-000000000003"
)

func TestAcademyClassSessionsAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	pool := testDatabase.OpenPool(t)
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	authorization := setupAcademyAdministrationIdentity(t, ctx, pool, base)
	clock := &mutableAcademyClock{now: base.Add(10 * time.Minute)}
	authorizer := identityAcademyAuthorizer{service: authorization}
	admin, err := academy.NewAdministrationService(
		academy.NewPostgreSQLAdministrationStore(pool), authorizer,
		&sequenceAcademyIDs{ids: []string{
			academyIntegrationCohortID, academyIntegrationCourseID,
			academyIntegrationLeadID, academyIntegrationCurriculumID,
			academyIntegrationChangeReviewID, academyIntegrationApprovalReviewID,
		}}, clock,
	)
	if err != nil {
		t.Fatalf("NewAdministrationService() error = %v", err)
	}
	content, err := academy.NewCurriculumContentService(
		academy.NewPostgreSQLCurriculumContentStore(pool), authorizer,
		&sequenceAcademyIDs{ids: []string{academyIntegrationWeekID, academyIntegrationMaterialID}}, clock,
	)
	if err != nil {
		t.Fatalf("NewCurriculumContentService() error = %v", err)
	}
	cohort := createAcademyIntegrationCohort(t, ctx, admin, base)
	course, lead := createAcademyIntegrationCourse(t, ctx, admin, clock, cohort)
	version := exerciseAcademyCurriculumReview(t, ctx, admin, content, clock, course, lead)
	course = publishAcademyIntegrationCourse(t, ctx, admin, clock, course, version)

	sessions, err := academy.NewClassSessionService(
		academy.NewPostgreSQLClassSessionStore(pool), authorizer,
		&sequenceAcademyIDs{ids: []string{
			academyIntegrationSessionID, academyIntegrationRescheduleID,
			academyIntegrationStaleID,
			academyIntegrationRecordingID,
		}}, clock,
	)
	if err != nil {
		t.Fatalf("NewClassSessionService() error = %v", err)
	}
	startsAt := cohort.StartsAt.Add(24 * time.Hour)
	created, err := sessions.Create(ctx, academy.CreateClassSessionInput{
		ActorID: academy.UserID(academyLeadUserID), CourseID: course.ID,
		CurriculumWeekID: academy.CurriculumWeekID(academyIntegrationWeekID),
		Title:            "Platform foundations", MeetingURL: "https://meet.example.test/foundations?pwd=secret",
		StartsAt: startsAt, EndsAt: startsAt.Add(2 * time.Hour),
	})
	if err != nil {
		t.Fatalf("Create class session: %v", err)
	}
	newStartsAt := startsAt.Add(24 * time.Hour)
	clock.Advance(time.Minute)
	rescheduled, err := sessions.Reschedule(ctx, academy.RescheduleClassSessionInput{
		ActorID: academy.UserID(academyLeadUserID), SessionID: created.Session.ID,
		ExpectedUpdatedAt: created.Session.UpdatedAt, StartsAt: newStartsAt,
		EndsAt: newStartsAt.Add(2 * time.Hour), Reason: "Guest availability changed.",
	})
	if err != nil || len(rescheduled.Reschedules) != 1 {
		t.Fatalf("Reschedule class session = %+v, %v", rescheduled, err)
	}
	_, err = sessions.Reschedule(ctx, academy.RescheduleClassSessionInput{
		ActorID: academy.UserID(academyLeadUserID), SessionID: created.Session.ID,
		ExpectedUpdatedAt: created.Session.UpdatedAt, StartsAt: newStartsAt.Add(time.Hour),
		EndsAt: newStartsAt.Add(3 * time.Hour), Reason: "Stale writer.",
	})
	if !errors.Is(err, academy.ErrConcurrentAdministrationUpdate) {
		t.Fatalf("stale reschedule error = %v", err)
	}
	clock.now = newStartsAt.Add(time.Minute)
	published, err := sessions.PublishRecording(ctx, academy.PublishSessionRecordingInput{
		ActorID: academy.UserID(academyLeadUserID), SessionID: created.Session.ID,
		ExpectedUpdatedAt: rescheduled.Session.UpdatedAt, Title: "Session recording",
		URL: "https://video.example.test/private/foundations",
	})
	if err != nil || len(published.Recordings) != 1 || published.Recordings[0].Position != 1 {
		t.Fatalf("Publish recording = %+v, %v", published, err)
	}

	adminView, err := sessions.Get(ctx, academy.UserID(academyAdminUserID), created.Session.ID)
	if err != nil || !adminView.CanManage || len(adminView.Reschedules) != 1 || len(adminView.Recordings) != 1 || adminView.Status != academy.ClassSessionStatusLive {
		t.Fatalf("admin session view = %+v, %v", adminView, err)
	}
	page, err := sessions.ListByCourse(ctx, academy.UserID(academyAdminUserID), course.ID, 20, 0)
	if err != nil || page.Total != 1 || len(page.Items) != 1 {
		t.Fatalf("class session page = %+v, %v", page, err)
	}
	if _, err := sessions.Get(ctx, academy.UserID(academyDeniedUserID), created.Session.ID); !errors.Is(err, academy.ErrClassSessionForbidden) {
		t.Fatalf("denied class session read error = %v", err)
	}

	assertClassSessionHistoryImmutable(t, ctx, pool)
	assertClassSessionEventsContainNoLocationsOrReasons(t, ctx, pool, created.Session.ID)
}

func assertClassSessionHistoryImmutable(t *testing.T, ctx context.Context, pool academy.AdministrationDatabase) {
	t.Helper()
	_, err := pool.Exec(ctx, `UPDATE academy.class_session_reschedules SET reason='changed' WHERE id=$1::uuid`, academyIntegrationRescheduleID)
	assertDatabaseConstraint(t, err, "immutable reschedule")
	_, err = pool.Exec(ctx, `DELETE FROM academy.class_session_recordings WHERE id=$1::uuid`, academyIntegrationRecordingID)
	assertDatabaseConstraint(t, err, "immutable recording")
	_, err = pool.Exec(ctx, `
		UPDATE academy.class_sessions
		SET starts_at=starts_at + INTERVAL '1 hour',
		    ends_at=ends_at + INTERVAL '1 hour',
		    updated_at=updated_at + INTERVAL '1 second'
		WHERE id=$1::uuid`, academyIntegrationSessionID)
	assertDatabaseConstraint(t, err, "reschedule without history")
	_, err = pool.Exec(ctx, `
		INSERT INTO academy.class_session_recordings (
		    id,session_id,position,title,url,published_by_user_id,published_at
		)
		SELECT $1::uuid,id,2,'Too early','https://video.example.test/too-early',
		       $2::uuid,starts_at - INTERVAL '1 second'
		FROM academy.class_sessions WHERE id=$3::uuid`,
		academyIntegrationInvalidRecordingID, academyLeadUserID,
		academyIntegrationSessionID)
	assertDatabaseConstraint(t, err, "recording before session start")
}

func assertClassSessionEventsContainNoLocationsOrReasons(t *testing.T, ctx context.Context, pool academy.AdministrationDatabase, sessionID academy.ClassSessionID) {
	t.Helper()
	rows, err := pool.Query(ctx, `SELECT event_type,payload FROM shared.outbox_events WHERE subject=$1 ORDER BY occurred_at`, sessionID)
	if err != nil {
		t.Fatalf("query class session events: %v", err)
	}
	defer rows.Close()
	want := []string{academy.AcademyClassSessionScheduledEventType, academy.AcademyClassSessionRescheduledEventType, academy.AcademySessionRecordingPublishedEventType}
	got := make([]string, 0, len(want))
	for rows.Next() {
		var eventType string
		var payload []byte
		if err := rows.Scan(&eventType, &payload); err != nil {
			t.Fatalf("scan class session event: %v", err)
		}
		got = append(got, eventType)
		encoded := string(payload)
		if strings.Contains(encoded, "meet.example") || strings.Contains(encoded, "video.example") || strings.Contains(encoded, "availability") || strings.Contains(encoded, "Platform foundations") {
			t.Errorf("class session event leaks sensitive content: %s", encoded)
		}
		var decoded map[string]any
		if err := json.Unmarshal(payload, &decoded); err != nil || decoded["classSessionId"] != string(sessionID) {
			t.Errorf("class session event payload = %#v, %v", decoded, err)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("class session event types = %v, want %v", got, want)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Errorf("class session event %d = %s, want %s", index, got[index], want[index])
		}
	}
}

func assertDatabaseConstraint(t *testing.T, err error, label string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), "23514") {
		t.Fatalf("%s error = %v, want PostgreSQL check violation", label, err)
	}
}
