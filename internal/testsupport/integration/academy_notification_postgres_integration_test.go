package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

func TestAcademyNotificationsAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool := testDatabase.OpenPool(t)
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	authorization := setupAcademyAdministrationIdentity(t, ctx, pool, base)
	users := identity.NewUserRepository(pool)
	createWorkflowUserWithStatus(t, ctx, users, discussionLearnerOne, "notification-one@example.com", base.Add(time.Millisecond), identity.UserStatusActive)
	createWorkflowUserWithStatus(t, ctx, users, discussionLearnerTwo, "notification-two@example.com", base.Add(2*time.Millisecond), identity.UserStatusActive)
	cohort, course := createPublishedWorkflowCourse(t, ctx, pool, authorization, base)
	applications, err := academy.NewApplicationEnrollmentService(academy.NewPostgreSQLApplicationEnrollmentStore(pool), postgresWorkflowIdentity{users: users, authorization: authorization}, &concurrentAcademyIDs{}, &mutableAcademyClock{now: cohort.ApplicationsOpenAt.Add(time.Minute)})
	if err != nil {
		t.Fatalf("construct enrollment service: %v", err)
	}
	createDiscussionEnrollment(t, ctx, pool, applications, discussionLearnerOne, discussionPaymentOne, cohort, course, cohort.ApplicationsOpenAt.Add(3*time.Minute))
	createDiscussionEnrollment(t, ctx, pool, applications, discussionLearnerTwo, discussionPaymentTwo, cohort, course, cohort.ApplicationsOpenAt.Add(5*time.Minute))

	now := cohort.ApplicationsOpenAt.Add(7 * time.Minute)
	notifications, err := academy.NewPostgreSQLNotificationService(pool)
	if err != nil {
		t.Fatalf("construct notification service: %v", err)
	}
	disabled, err := notifications.ReplacePreferences(ctx, academy.ReplaceNotificationPreferencesInput{UserID: academy.UserID(discussionLearnerTwo), ExpectedVersion: 0, CourseUpdatesInApp: true, CourseworkInApp: true}, now)
	if err != nil || disabled.Version != 1 || disabled.DiscussionsInApp {
		t.Fatalf("disabled preferences = %+v, %v", disabled, err)
	}

	discussions, err := academy.NewDiscussionService(academy.NewPostgreSQLDiscussionStore(pool), identityAcademyAuthorizer{service: authorization}, &concurrentAcademyIDs{}, &mutableAcademyClock{now: now.Add(time.Minute)})
	if err != nil {
		t.Fatalf("construct discussion service: %v", err)
	}
	thread, err := discussions.CreateThread(ctx, academy.CreateDiscussionThreadInput{ActorID: academy.UserID(discussionLearnerOne), CourseID: course.ID, Draft: academy.DiscussionThreadDraft{Title: "Notification projection", Content: "Mention the exact-course learner once.", Category: academy.DiscussionCategoryLearning, MentionUserIDs: []academy.UserID{academy.UserID(discussionLearnerTwo)}}})
	if err != nil {
		t.Fatalf("create mentioned thread: %v", err)
	}
	event := loadNotificationEvent(t, ctx, pool, academy.AcademyDiscussionThreadCreatedEventType, string(thread.ID))
	projector, err := academy.NewNotificationProjectionHandler(pool)
	if err != nil {
		t.Fatalf("construct notification projector: %v", err)
	}
	if err := projector.Handle(ctx, event); err != nil {
		t.Fatalf("project disabled event: %v", err)
	}
	page, err := notifications.List(ctx, academy.UserID(discussionLearnerTwo), false, 20, 0, now.Add(2*time.Minute))
	if err != nil || page.Total != 0 {
		t.Fatalf("disabled notification page = %+v, %v", page, err)
	}

	enabled, err := notifications.ReplacePreferences(ctx, academy.ReplaceNotificationPreferencesInput{UserID: academy.UserID(discussionLearnerTwo), ExpectedVersion: 1, CourseUpdatesInApp: true, CourseworkInApp: true, DiscussionsInApp: true}, now.Add(3*time.Minute))
	if err != nil || enabled.Version != 2 {
		t.Fatalf("enabled preferences = %+v, %v", enabled, err)
	}
	if _, err := notifications.ReplacePreferences(ctx, academy.ReplaceNotificationPreferencesInput{UserID: academy.UserID(discussionLearnerTwo), ExpectedVersion: 1, DiscussionsInApp: true}, now.Add(4*time.Minute)); !errors.Is(err, academy.ErrNotificationConflict) {
		t.Fatalf("stale preference error = %v", err)
	}
	if err := projector.Handle(ctx, event); err != nil {
		t.Fatalf("project enabled event: %v", err)
	}
	if err := projector.Handle(ctx, event); err != nil {
		t.Fatalf("replay projected event: %v", err)
	}
	page, err = notifications.List(ctx, academy.UserID(discussionLearnerTwo), true, 20, 0, now.Add(5*time.Minute))
	if err != nil || page.Total != 1 || len(page.Items) != 1 || page.Items[0].Kind != "discussion_mention" || page.Items[0].SubjectID != string(thread.ID) {
		t.Fatalf("projected notification page = %+v, %v", page, err)
	}
	if count, err := notifications.UnreadCount(ctx, academy.UserID(discussionLearnerTwo), now.Add(5*time.Minute)); err != nil || count != 1 {
		t.Fatalf("unread count = %d, %v", count, err)
	}
	readAt := now.Add(6 * time.Minute)
	read, err := notifications.MarkRead(ctx, academy.UserID(discussionLearnerTwo), page.Items[0].ID, readAt)
	if err != nil || read.ReadAt == nil || !read.ReadAt.Equal(readAt) {
		t.Fatalf("read notification = %+v, %v", read, err)
	}
	if _, err := notifications.MarkRead(ctx, academy.UserID(discussionLearnerTwo), page.Items[0].ID, readAt.Add(time.Minute)); err != nil {
		t.Fatalf("idempotent mark read: %v", err)
	}
	if _, err := notifications.MarkRead(ctx, academy.UserID(discussionLearnerOne), page.Items[0].ID, readAt); !errors.Is(err, academy.ErrNotificationNotFound) {
		t.Fatalf("cross-user mark read error = %v", err)
	}
	if changed, err := notifications.MarkAllRead(ctx, academy.UserID(discussionLearnerTwo), readAt.Add(time.Minute)); err != nil || changed != 0 {
		t.Fatalf("idempotent mark all = %d, %v", changed, err)
	}
}

func loadNotificationEvent(t *testing.T, ctx context.Context, pool academy.AdministrationDatabase, eventType, subject string) outbox.StoredEvent {
	t.Helper()
	var event outbox.StoredEvent
	var payload []byte
	err := pool.QueryRow(ctx, `SELECT id::text,event_type,event_version,source,subject,payload,occurred_at,created_at FROM shared.outbox_events WHERE event_type=$1 AND subject=$2 ORDER BY created_at DESC LIMIT 1`, eventType, subject).Scan(&event.ID, &event.Type, &event.Version, &event.Source, &event.Subject, &payload, &event.OccurredAt, &event.CreatedAt)
	if err != nil {
		t.Fatalf("load notification event: %v", err)
	}
	event.Payload = json.RawMessage(payload)
	return event
}
