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
	disciplineLearnerUserID identity.UserID        = "b1000000-0000-4000-8000-000000000001"
	disciplineBillingEvent  academy.BillingEventID = "b2000000-0000-4000-8000-000000000002"
	disciplinePermissionID  identity.PermissionID  = "00000000-0000-4000-8000-000000000023"
)

func TestAcademyDisciplineAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool := testDatabase.OpenPool(t)
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	authorization := setupAcademyAdministrationIdentity(t, ctx, pool, base)
	grantDisciplinePermission(t, ctx, pool, base)
	users := identity.NewUserRepository(pool)
	createWorkflowUserWithStatus(t, ctx, users, disciplineLearnerUserID, "discipline-learner@example.com", base.Add(time.Millisecond), identity.UserStatusActive)
	cohort, course := createPublishedWorkflowCourse(t, ctx, pool, authorization, base)

	applicationClock := &mutableAcademyClock{now: cohort.ApplicationsOpenAt.Add(time.Minute)}
	applications, err := academy.NewApplicationEnrollmentService(
		academy.NewPostgreSQLApplicationEnrollmentStore(pool),
		postgresWorkflowIdentity{users: users, authorization: authorization},
		&concurrentAcademyIDs{}, applicationClock,
	)
	if err != nil {
		t.Fatalf("construct enrollment service: %v", err)
	}
	submission, err := applications.SubmitApplication(ctx, workflowSubmissionInput(disciplineLearnerUserID, cohort.ID, course.ID))
	if err != nil {
		t.Fatalf("submit application: %v", err)
	}
	applicationClock.Advance(time.Minute)
	_, pending, err := applications.ConfirmApplicationPayment(ctx, academy.ConfirmApplicationPaymentInput{
		ApplicationID: submission.Application.ID, BillingEventID: disciplineBillingEvent,
		PayerUserID: academy.UserID(disciplineLearnerUserID), PaidAt: applicationClock.now,
	})
	if err != nil {
		t.Fatalf("confirm application payment: %v", err)
	}
	active := activateEnrollmentFixture(t, ctx, pool, pending, applicationClock.now.Add(time.Minute))

	clock := &mutableAcademyClock{now: active.UpdatedAt.Add(time.Minute)}
	service, err := academy.NewDisciplineService(
		academy.NewPostgreSQLDisciplineStore(pool), identityAcademyAuthorizer{service: authorization},
		&concurrentAcademyIDs{}, clock,
	)
	if err != nil {
		t.Fatalf("construct discipline service: %v", err)
	}
	if _, err := service.Issue(ctx, academy.IssueDisciplinaryActionInput{
		ActorID: academy.UserID(academyDeniedUserID), EnrollmentID: active.ID,
		Type: academy.DisciplinaryActionWarning, Reason: "Unauthorized warning.",
	}); !errors.Is(err, academy.ErrDisciplineForbidden) {
		t.Fatalf("unauthorized issue error = %v", err)
	}

	warningReason := "Repeatedly disrupted the live class after a direct reminder."
	warning, err := service.Issue(ctx, academy.IssueDisciplinaryActionInput{
		ActorID: academy.UserID(academyAdminUserID), EnrollmentID: active.ID,
		Type: academy.DisciplinaryActionWarning, Reason: warningReason,
	})
	if err != nil || warning.Status != academy.DisciplinaryActionRecorded {
		t.Fatalf("warning = %+v, %v", warning, err)
	}

	clock.Advance(time.Minute)
	const workers = 2
	results := make(chan error, workers)
	var wait sync.WaitGroup
	for range workers {
		wait.Add(1)
		go func() {
			defer wait.Done()
			_, issueErr := service.Issue(ctx, academy.IssueDisciplinaryActionInput{
				ActorID: academy.UserID(academyAdminUserID), EnrollmentID: active.ID,
				Type: academy.DisciplinaryActionProbation, Reason: "Fourteen-day academic engagement review.",
			})
			results <- issueErr
		}()
	}
	wait.Wait()
	close(results)
	successes, conflicts := 0, 0
	for issueErr := range results {
		switch {
		case issueErr == nil:
			successes++
		case errors.Is(issueErr, academy.ErrDisciplineConflict):
			conflicts++
		default:
			t.Fatalf("concurrent probation error = %v", issueErr)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("concurrent probation results successes=%d conflicts=%d", successes, conflicts)
	}

	clock.Advance(time.Minute)
	suspension, err := service.Issue(ctx, academy.IssueDisciplinaryActionInput{
		ActorID: academy.UserID(academyAdminUserID), EnrollmentID: active.ID,
		Type: academy.DisciplinaryActionSuspension, Reason: "Access paused while the conduct incident is reviewed.",
	})
	if err != nil {
		t.Fatalf("suspend: %v", err)
	}
	suspended, err := academy.NewPostgreSQLApplicationEnrollmentStore(pool).FindEnrollment(ctx, active.ID)
	if err != nil || suspended.Status != academy.EnrollmentStatusSuspended || suspended.CanAccess() {
		t.Fatalf("suspended enrollment = %+v, %v", suspended, err)
	}
	clock.Advance(time.Minute)
	resolvedSuspension, err := service.Resolve(ctx, academy.ResolveDisciplinaryActionInput{
		ActorID: academy.UserID(academyAdminUserID), EnrollmentID: active.ID,
		ActionID: suspension.ID, ExpectedUpdatedAt: suspension.UpdatedAt,
		ResolutionNote: "The review is complete and disciplinary access suspension is lifted.",
	})
	if err != nil || resolvedSuspension.Status != academy.DisciplinaryActionResolved {
		t.Fatalf("resolved suspension = %+v, %v", resolvedSuspension, err)
	}

	clock.Advance(time.Minute)
	disqualification, err := service.Issue(ctx, academy.IssueDisciplinaryActionInput{
		ActorID: academy.UserID(academyAdminUserID), EnrollmentID: active.ID,
		Type: academy.DisciplinaryActionDisqualification, Reason: "Confirmed serious breach after documented review.",
	})
	if err != nil {
		t.Fatalf("disqualify: %v", err)
	}
	disqualified, err := academy.NewPostgreSQLApplicationEnrollmentStore(pool).FindEnrollment(ctx, active.ID)
	if err != nil || disqualified.Status != academy.EnrollmentStatusDisqualified || disqualified.CanAccess() {
		t.Fatalf("disqualified enrollment = %+v, %v", disqualified, err)
	}
	clock.Advance(time.Minute)
	if _, err := service.Resolve(ctx, academy.ResolveDisciplinaryActionInput{
		ActorID: academy.UserID(academyAdminUserID), EnrollmentID: active.ID,
		ActionID: disqualification.ID, ExpectedUpdatedAt: disqualification.UpdatedAt,
		ResolutionNote: "Administrative appeal was approved with corrective controls.",
	}); err != nil {
		t.Fatalf("resolve disqualification: %v", err)
	}

	history, err := service.List(ctx, academy.UserID(disciplineLearnerUserID), active.ID, 100)
	if err != nil || len(history) != 4 || history[len(history)-1].Reason != warningReason {
		t.Fatalf("learner history = %+v, %v", history, err)
	}
	if _, err := service.List(ctx, academy.UserID(academyDeniedUserID), active.ID, 100); !errors.Is(err, academy.ErrDisciplineForbidden) {
		t.Fatalf("cross-user history error = %v", err)
	}
	assertDisciplinePersistence(t, ctx, pool, active.ID, warningReason)
}

func grantDisciplinePermission(t *testing.T, ctx context.Context, pool academy.AdministrationDatabase, base time.Time) {
	t.Helper()
	if _, err := identity.NewAuthorizationRepository(pool).GrantPermission(ctx, identity.RolePermission{
		RoleID: academyAdminRoleID, PermissionID: disciplinePermissionID, GrantedAt: base.Add(3 * time.Second),
	}); err != nil && !errors.Is(err, identity.ErrRolePermissionAlreadyGranted) {
		t.Fatalf("grant discipline permission: %v", err)
	}
}

func assertDisciplinePersistence(t *testing.T, ctx context.Context, pool academy.AdministrationDatabase, enrollmentID academy.EnrollmentID, warningReason string) {
	t.Helper()
	var warnings, activeProbation int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FILTER (WHERE action_type='warning'),COUNT(*) FILTER (WHERE action_type='probation' AND status='active') FROM academy.disciplinary_actions WHERE enrollment_id=$1::uuid`, enrollmentID).Scan(&warnings, &activeProbation); err != nil || warnings != 1 || activeProbation != 1 {
		t.Fatalf("discipline counts warnings=%d activeProbation=%d error=%v", warnings, activeProbation, err)
	}
	rows, err := pool.Query(ctx, `SELECT event_type,payload::text FROM shared.outbox_events WHERE event_type IN ($1,$2)`, academy.AcademyDisciplinaryActionIssuedEventType, academy.AcademyDisciplinaryActionResolvedEventType)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		count++
		var eventType, payload string
		if err := rows.Scan(&eventType, &payload); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(payload, warningReason) {
			t.Fatalf("discipline event leaked reason: %s", payload)
		}
		var decoded map[string]any
		if err := json.Unmarshal([]byte(payload), &decoded); err != nil || decoded["disciplinaryActionId"] == nil || decoded["enrollmentId"] != string(enrollmentID) {
			t.Fatalf("discipline event %s payload = %#v, %v", eventType, decoded, err)
		}
	}
	if count != 6 {
		t.Fatalf("discipline event count = %d, want 6", count)
	}
	_, err = pool.Exec(ctx, `UPDATE academy.disciplinary_actions SET reason='' WHERE id=(SELECT id FROM academy.disciplinary_actions WHERE enrollment_id=$1::uuid LIMIT 1)`, enrollmentID)
	if err == nil {
		t.Fatal("empty disciplinary reason unexpectedly accepted")
	}
}
