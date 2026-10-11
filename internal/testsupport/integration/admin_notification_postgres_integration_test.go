package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/Kybern-Nexus/kybern-api/internal/admin"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/adminnotification"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"github.com/google/uuid"
	"testing"
	"time"
)

func TestAdminOperationalNotificationsAgainstPostgreSQL(t *testing.T) {
	testDB := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	pool := testDB.OpenPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	base := time.Now().UTC().Add(-time.Hour)
	auth := setupAcademyAdministrationIdentity(t, ctx, pool, base)
	service, err := admin.NewService(pool, adminnotification.Authorizer{Identity: auth})
	if err != nil {
		t.Fatal(err)
	}
	handler, _ := adminnotification.NewHandler(pool)
	now := time.Now().UTC()
	subject := uuid.NewString()
	events := []struct {
		kind, source string
		payload      map[string]any
	}{
		{"academy.curriculum.submitted.v1", "kybern-api/academy", map[string]any{"curriculumVersionId": subject, "actorId": academyLeadUserID}},
		{"academy.session.rescheduled.v1", "kybern-api/academy", map[string]any{"classSessionId": subject, "actorId": academyLeadUserID}},
		{"academy.session.cancelled.v1", "kybern-api/academy", map[string]any{"classSessionId": subject, "actorId": academyLeadUserID}},
		{"identity.security.recorded.v1", "identity", map[string]any{"operation": "invitation_accept", "outcome": "success", "roleId": academyInstructorRoleID, "userId": academyLeadUserID, "actorId": academyAdminUserID, "clientIp": "private"}},
		{"workforce.member.status_changed.v1", "kybern-api/workforce", map[string]any{"memberId": subject, "to": "ended"}},
		{"consulting.lead.created.v1", "kybern-api/consulting", map[string]any{}},
	}
	for _, e := range events {
		data, _ := json.Marshal(e.payload)
		event := outbox.StoredEvent{ID: uuid.NewString(), Event: outbox.Event{Type: e.kind, Source: e.source, Version: 1, Subject: subject, Payload: data, OccurredAt: now.Add(-time.Minute)}}
		for range 2 {
			if err = handler.Handle(ctx, event); err != nil {
				t.Fatalf("%s: %v", e.kind, err)
			}
		}
	}
	user := string(academyAdminUserID)
	page, err := service.List(ctx, user, "", false, 2, 0, now)
	if err != nil || page.Total != 6 || len(page.Items) != 2 {
		t.Fatalf("page: %+v %v", page, err)
	}
	filtered, err := service.List(ctx, user, "academy", true, 20, 0, now)
	if err != nil || filtered.Total != 3 {
		t.Fatalf("filter: %+v %v", filtered, err)
	}
	if n, err := service.Count(ctx, user, now); err != nil || n != 6 {
		t.Fatalf("count: %d %v", n, err)
	}
	if _, err = service.List(ctx, string(academyLeadUserID), "", false, 20, 0, now); !errors.Is(err, admin.ErrForbidden) {
		t.Fatalf("instructor inbox: %v", err)
	}
	// Create another admin recipient to prove mark-read cannot cross ownership.
	other := string(academyDeniedUserID)
	_, err = pool.Exec(ctx, `INSERT INTO auth.role_assignments(id,user_id,role_id,granted_at) VALUES($1::uuid,$2::uuid,$3::uuid,$4)`, uuid.NewString(), other, academyAdminRoleID, base.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.MarkRead(ctx, other, page.Items[0].ID, now); !errors.Is(err, admin.ErrNotFound) {
		t.Fatalf("cross-owner read: %v", err)
	}
	first, err := service.MarkRead(ctx, user, page.Items[0].ID, now)
	if err != nil || first.ReadAt == nil {
		t.Fatal(err)
	}
	again, err := service.MarkRead(ctx, user, first.ID, now.Add(time.Minute))
	if err != nil || !again.ReadAt.Equal(*first.ReadAt) {
		t.Fatalf("non-idempotent read: %+v %v", again, err)
	}
	if n, err := service.MarkAllRead(ctx, user, now); err != nil || n != 5 {
		t.Fatalf("read all: %d %v", n, err)
	}
	if n, err := service.MarkAllRead(ctx, user, now); err != nil || n != 0 {
		t.Fatalf("repeat read all: %d %v", n, err)
	}
	// All fixture events have the same occurred_at and UUID ordering is random.
	// Always attempt a real change, even if the first row is already cancelled.
	if _, err = pool.Exec(ctx, `UPDATE admin.notifications SET kind=CASE WHEN kind='session_cancelled' THEN 'session_rescheduled' ELSE 'session_cancelled' END WHERE id=$1::uuid`, first.ID); err == nil {
		t.Fatal("immutable notification changed")
	}
	// Historic notices disappear as soon as the domain permission is removed.
	_, err = pool.Exec(ctx, `DELETE FROM auth.role_permissions WHERE role_id=$1::uuid AND permission_id IN(SELECT id FROM auth.permissions WHERE permission_key='academy.course.administer')`, academyAdminRoleID)
	if err != nil {
		t.Fatal(err)
	}
	page, err = service.List(ctx, user, "", false, 20, 0, now)
	if err != nil || page.Total != 4 {
		t.Fatalf("revoked domain scope: %+v %v", page, err)
	}
	expired, err := service.List(ctx, user, "", false, 20, 0, now.Add(181*24*time.Hour))
	if err != nil || expired.Total != 0 {
		t.Fatalf("retention: %+v %v", expired, err)
	}
	_, err = pool.Exec(ctx, `DELETE FROM auth.role_permissions WHERE role_id=$1::uuid AND permission_id IN(SELECT id FROM auth.permissions WHERE permission_key='admin.notification.read')`, academyAdminRoleID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.Count(ctx, user, now); !errors.Is(err, admin.ErrForbidden) {
		t.Fatalf("revoked inbox entry: %v", err)
	}
	if _, err = service.List(ctx, user, "invalid", false, 20, 0, now); !errors.Is(err, admin.ErrInvalid) {
		t.Fatal("accepted invalid category")
	}
}
