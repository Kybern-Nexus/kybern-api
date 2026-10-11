package integration_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/instructoradmin"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestInstructorLifecycleAgainstPostgreSQL(t *testing.T) {
	db := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool := db.OpenPool(t)
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	authorization := setupAcademyAdministrationIdentity(t, ctx, pool, base)
	cohort, course := createPublishedWorkflowCourse(t, ctx, pool, authorization, base)
	service := instructoradmin.New(pool)
	actor := academy.UserID(academyAdminUserID)
	lead, assistant, replacement := string(academyLeadUserID), string(academyAssistantUserID), string(academyReplacementUserID)
	change := func(user, operation, courseID, assignmentID, replacementID string) error {
		return service.Change(ctx, actor, user, operation, courseID, assignmentID, replacementID, "Staffing acceptance check")
	}
	auditCount := func() int {
		t.Helper()
		var count int
		if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM shared.outbox_events WHERE event_type='academy.instructor.administration.v1'`).Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}
	historyCount := func() int {
		t.Helper()
		var count int
		if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM academy.curriculum_versions WHERE course_id=$1::uuid`, course.ID).Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}
	if _, err := service.List(ctx, academy.UserID(academyDeniedUserID), "", 20, 0); !errors.Is(err, academy.ErrAdministrationForbidden) {
		t.Fatalf("unauthorized directory: %v", err)
	}
	if err := service.Change(ctx, academy.UserID(academyLeadUserID), assistant, "assign-assistant", string(course.ID), "", "", "Denied"); !errors.Is(err, academy.ErrAdministrationForbidden) {
		t.Fatalf("instructor administered staffing: %v", err)
	}
	if err := service.Change(ctx, actor, assistant, "revoke-access", "", "", "", " "); !errors.Is(err, academy.ErrInvalidModel) {
		t.Fatalf("blank audit reason: %v", err)
	}
	if auditCount() != 0 {
		t.Fatal("denied changes emitted success audits")
	}
	if err := change(lead, "revoke-access", "", "", ""); !errors.Is(err, academy.ErrAdministrationConflict) {
		t.Fatalf("removed current lead access: %v", err)
	}
	if err := change(lead, "remove-assignment", "", string(course.LeadInstructorAssignmentID), ""); !errors.Is(err, academy.ErrAdministrationConflict) {
		t.Fatalf("removed lead without handover: %v", err)
	}
	if err := change(string(actor), "revoke-access", "", "", ""); !errors.Is(err, academy.ErrAdministrationConflict) {
		t.Fatalf("self revocation: %v", err)
	}

	if err := change(assistant, "assign-assistant", string(course.ID), "", ""); err != nil {
		t.Fatalf("assign assistant: %v", err)
	}
	assigned, err := service.Assignments(ctx, actor, assistant, 20, 0)
	if err != nil || assigned.Total != 1 || len(assigned.Items) != 1 || assigned.Items[0].Role != "assistant" {
		t.Fatalf("assistant assignments: %+v, %v", assigned, err)
	}
	assistantID := assigned.Items[0].ID
	if err := change(assistant, "remove-assignment", "", assistantID, ""); err != nil {
		t.Fatalf("remove assistant: %v", err)
	}
	ended, err := service.Assignments(ctx, actor, assistant, 20, 0)
	if err != nil || ended.Total != 1 || ended.Items[0].RevokedAt == nil {
		t.Fatalf("missing assignment history: %+v, %v", ended, err)
	}
	reporting, err := academy.NewPostgreSQLReportingService(pool, identityAcademyAuthorizer{service: authorization})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reporting.Course(ctx, academy.UserID(assistant), course.ID); !errors.Is(err, academy.ErrReportingForbidden) {
		t.Fatalf("removed assistant retained course reporting: %v", err)
	}
	if err := change(assistant, "remove-assignment", "", assistantID, ""); !errors.Is(err, academy.ErrAdministrationConflict) {
		t.Fatalf("duplicate removal: %v", err)
	}

	beforeHistory := historyCount()
	if err := change(lead, "replace-lead", string(course.ID), "", replacement); err != nil {
		t.Fatalf("lead handover: %v", err)
	}
	if historyCount() != beforeHistory {
		t.Fatal("handover changed curriculum history")
	}
	old, err := service.Assignments(ctx, actor, lead, 20, 0)
	if err != nil || old.Total != 1 || old.Items[0].RevokedAt == nil {
		t.Fatalf("old lead history: %+v, %v", old, err)
	}
	if _, err := reporting.Course(ctx, academy.UserID(lead), course.ID); !errors.Is(err, academy.ErrReportingForbidden) {
		t.Fatalf("old lead retained reporting: %v", err)
	}
	if _, err := reporting.Course(ctx, academy.UserID(replacement), course.ID); err != nil {
		t.Fatalf("replacement lacks course access: %v", err)
	}
	if err := change(lead, "replace-lead", string(course.ID), "", assistant); !errors.Is(err, academy.ErrAdministrationConflict) {
		t.Fatalf("stale lead handover: %v", err)
	}

	// Independent administrative authority must never be disguised as removed teaching access.
	repo := identity.NewAuthorizationRepository(pool)
	extraAdminID := identity.RoleAssignmentID("d6000000-0000-4000-8000-000000000006")
	if _, err := repo.AssignRole(ctx, identity.RoleAssignment{ID: extraAdminID, UserID: academyAssistantUserID, RoleID: academyAdminRoleID, GrantedAt: base}); err != nil {
		t.Fatal(err)
	}
	if err := change(assistant, "revoke-access", "", "", ""); !errors.Is(err, academy.ErrAdministrationConflict) {
		t.Fatalf("independent admin authority removed: %v", err)
	}
	if _, err := repo.RevokeRoleAssignment(ctx, extraAdminID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}

	unrelatedRoleID := identity.RoleID("d7000000-0000-4000-8000-000000000007")
	unrelatedAssignmentID := identity.RoleAssignmentID("d8000000-0000-4000-8000-000000000008")
	if _, err := repo.CreateRole(ctx, identity.Role{ID: unrelatedRoleID, Key: "acceptance.unrelated", Name: "Unrelated access", CreatedAt: base, UpdatedAt: base}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.AssignRole(ctx, identity.RoleAssignment{ID: unrelatedAssignmentID, UserID: academyAssistantUserID, RoleID: unrelatedRoleID, GrantedAt: base}); err != nil {
		t.Fatal(err)
	}
	if err := change(assistant, "assign-assistant", string(course.ID), "", ""); err != nil {
		t.Fatalf("assistant reassignment: %v", err)
	}
	// Reproduce the application/DB clock skew deterministically. Revocation
	// cannot precede an assignment already observed under the Identity lock.
	if _, err := pool.Exec(ctx, `UPDATE academy.course_instructor_assignments SET assigned_at=clock_timestamp()+interval '1 second' WHERE instructor_user_id=$1::uuid AND role='assistant' AND revoked_at IS NULL`, assistant); err != nil {
		t.Fatal(err)
	}
	beforeAudits := auditCount()
	// Concurrent removal must commit once, including its audit and assistant revocations.
	results := make(chan error, 2)
	var group sync.WaitGroup
	for range 2 {
		group.Add(1)
		go func() { defer group.Done(); results <- change(assistant, "revoke-access", "", "", "") }()
	}
	group.Wait()
	close(results)
	successes, conflicts := 0, 0
	for err := range results {
		if err == nil {
			successes++
		} else if errors.Is(err, academy.ErrAdministrationConflict) {
			conflicts++
		} else {
			t.Fatalf("concurrent revoke: %v", err)
		}
	}
	if successes != 1 || conflicts != 1 || auditCount() != beforeAudits+1 {
		t.Fatalf("revocation outcomes: successes=%d conflicts=%d audits=%d", successes, conflicts, auditCount())
	}
	var invalidTimeline bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM academy.course_instructor_assignments WHERE instructor_user_id=$1::uuid AND revoked_at<assigned_at)`, assistant).Scan(&invalidTimeline); err != nil || invalidTimeline {
		t.Fatal("revocation chronology", err)
	}
	for _, permission := range []string{academy.PermissionCurriculumManage, academy.PermissionSessionManage, academy.PermissionAssignmentManage, academy.PermissionLabManage, academy.PermissionDiscussionModerate, academy.PermissionReportingRead} {
		allowed, err := authorization.HasPermission(ctx, academyAssistantUserID, permission)
		if err != nil || allowed {
			t.Fatalf("removed instructor retained %s: %t, %v", permission, allowed, err)
		}
	}
	var unrelatedActive bool
	if err := pool.QueryRow(ctx, `SELECT revoked_at IS NULL FROM auth.role_assignments WHERE id=$1::uuid`, unrelatedAssignmentID).Scan(&unrelatedActive); err != nil || !unrelatedActive {
		t.Fatalf("unrelated role: %t, %v", unrelatedActive, err)
	}
	revoked, err := service.Assignments(ctx, actor, assistant, 20, 0)
	if err != nil || revoked.Total != 2 {
		t.Fatalf("revoked teaching history: %+v, %v", revoked, err)
	}
	for _, assignment := range revoked.Items {
		if assignment.RevokedAt == nil {
			t.Fatal("revocation left a current assistant assignment")
		}
	}
	if err := change(assistant, "assign-assistant", string(course.ID), "", ""); !errors.Is(err, academy.ErrInstructorNotEligible) {
		t.Fatalf("reassigned revoked instructor: %v", err)
	}
	directory, err := service.List(ctx, actor, "academy-assistant", 1, 0)
	if err != nil || directory.Total != 1 || len(directory.Items) != 1 || directory.Items[0].AccessActive || directory.Items[0].Assignments != 0 {
		t.Fatalf("revoked directory: %+v, %v", directory, err)
	}
	if historyCount() != beforeHistory {
		t.Fatal("revocation changed curriculum history")
	}
	var badAudits int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM shared.outbox_events WHERE event_type='academy.instructor.administration.v1' AND (payload->>'actorId'<>$1 OR payload->>'reason'<>'Staffing acceptance check')`, actor).Scan(&badAudits); err != nil || badAudits != 0 {
		t.Fatalf("missing audit actor/reason: %d, %v", badAudits, err)
	}

	// Archived lead history may remain after access ends.
	admin, err := academy.NewPostgreSQLAdministrationService(pool, identityAcademyAuthorizer{service: authorization})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := admin.CloseCohortApplications(ctx, academy.CohortMutationInput{ActorID: actor, CohortID: cohort.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.ArchiveCourse(ctx, academy.CourseMutationInput{ActorID: actor, CourseID: course.ID}); err != nil {
		t.Fatal(err)
	}
	if err := change(replacement, "revoke-access", "", "", ""); err != nil {
		t.Fatalf("archived lead revocation: %v", err)
	}
	archived, err := service.Assignments(ctx, actor, replacement, 20, 0)
	if err != nil || archived.Total != 1 || archived.Items[0].Role != "lead" || archived.Items[0].CourseStatus != "archived" || archived.Items[0].RevokedAt != nil {
		t.Fatalf("archived lead history: %+v, %v", archived, err)
	}
	// The Identity account remains available to unrelated platform roles.
	var users int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM auth.users WHERE id=$1::uuid`, assistant).Scan(&users); err != nil || users != 1 {
		t.Fatalf("retained identity: %d, %v", users, err)
	}
}

// Pause after the replacement's permission read to prove that revocation cannot
// invalidate that eligibility until the handover transaction has completed.
type instructorEligibilityPauseDB struct {
	academy.AdministrationDatabase
	target  string
	reached chan struct{}
	resume  chan struct{}
}

func (db instructorEligibilityPauseDB) WithinTransaction(ctx context.Context, fn func(database.Transaction) error) error {
	return db.AdministrationDatabase.WithinTransaction(ctx, func(tx database.Transaction) error {
		return fn(instructorEligibilityPauseTx{Transaction: tx, db: db})
	})
}

type instructorEligibilityPauseTx struct {
	database.Transaction
	db instructorEligibilityPauseDB
}

func (tx instructorEligibilityPauseTx) QueryRow(ctx context.Context, query string, args ...any) pgx.Row {
	row := tx.Transaction.QueryRow(ctx, query, args...)
	if len(args) == 3 && fmt.Sprint(args[0]) == tx.db.target && fmt.Sprint(args[1]) == academy.PermissionCurriculumManage {
		return instructorEligibilityPauseRow{Row: row, ctx: ctx, reached: tx.db.reached, resume: tx.db.resume}
	}
	return row
}

type instructorEligibilityPauseRow struct {
	pgx.Row
	ctx     context.Context
	reached chan struct{}
	resume  chan struct{}
}

func (row instructorEligibilityPauseRow) Scan(dest ...any) error {
	if err := row.Row.Scan(dest...); err != nil {
		return err
	}
	close(row.reached)
	select {
	case <-row.resume:
		return nil
	case <-row.ctx.Done():
		return row.ctx.Err()
	}
}

func TestInstructorHandoverLocksReplacementAgainstPostgreSQL(t *testing.T) {
	db := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	pool := db.OpenPool(t)
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	authorization := setupAcademyAdministrationIdentity(t, ctx, pool, base)
	_, course := createPublishedWorkflowCourse(t, ctx, pool, authorization, base)
	paused := instructorEligibilityPauseDB{AdministrationDatabase: pool, target: string(academyReplacementUserID), reached: make(chan struct{}), resume: make(chan struct{})}
	done := make(chan error, 1)
	go func() {
		done <- instructoradmin.New(paused).Change(ctx, academy.UserID(academyAdminUserID), string(academyLeadUserID), "replace-lead", string(course.ID), "", string(academyReplacementUserID), "Concurrent handover acceptance")
	}()
	select {
	case <-paused.reached:
	case <-ctx.Done():
		t.Fatal("handover did not reach eligibility read")
	}
	// NOWAIT is deterministic: a second transaction cannot lock the replacement.
	lockErr := pool.WithinTransaction(ctx, func(tx database.Transaction) error {
		_, err := tx.Exec(ctx, `SELECT id FROM auth.users WHERE id=$1::uuid FOR UPDATE NOWAIT`, academyReplacementUserID)
		return err
	})
	close(paused.resume)
	if err := <-done; err != nil {
		t.Fatalf("handover: %v", err)
	}
	var pgErr *pgconn.PgError
	if !errors.As(lockErr, &pgErr) || pgErr.Code != "55P03" {
		t.Fatalf("replacement identity was not locked: %v", lockErr)
	}
	if err := instructoradmin.New(pool).Change(ctx, academy.UserID(academyAdminUserID), string(academyReplacementUserID), "revoke-access", "", "", "", "Concurrent revoke acceptance"); !errors.Is(err, academy.ErrAdministrationConflict) {
		t.Fatalf("current replacement lead revoked: %v", err)
	}
}
