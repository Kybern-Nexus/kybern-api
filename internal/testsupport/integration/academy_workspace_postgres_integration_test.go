package integration_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

func TestDevelopmentQAEnrollmentAgainstPostgreSQL(t *testing.T) {
	db := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	pool := db.OpenPool(t)
	base := time.Now().UTC().Add(-10 * 24 * time.Hour).Truncate(time.Microsecond)
	authorization := setupAcademyAdministrationIdentity(t, ctx, pool, base)
	grantEnrollmentAdministrationPermission(t, ctx, pool, base)
	users := identity.NewUserRepository(pool)
	for index, id := range []identity.UserID{workflowApplicantAID, workflowApplicantBID, workflowApplicantCID} {
		createWorkflowUserWithStatus(t, ctx, users, id, string(id)+"@example.com", base.Add(time.Duration(index)*time.Second), identity.UserStatusActive)
	}
	cohort, course := createPublishedWorkflowCourse(t, ctx, pool, authorization, base)
	service, err := academy.NewPostgreSQLAdministrationService(pool, identityAcademyAuthorizer{service: authorization})
	if err != nil {
		t.Fatal(err)
	}
	input := academy.CohortMutationInput{ActorID: academy.UserID(academyAdminUserID), CohortID: cohort.ID}
	if _, err = service.CloseCohortApplications(ctx, input); err != nil {
		t.Fatal(err)
	}
	if _, err = service.StartCohort(ctx, input); err != nil {
		t.Fatal(err)
	}
	fixtures, err := academy.NewDevelopmentEnrollmentFixtures(pool, postgresWorkflowIdentity{users: users, authorization: authorization})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = fixtures.Enroll(ctx, academy.UserID(academyAdminUserID), academy.UserID(workflowApplicantAID), course.ID); !errors.Is(err, academy.ErrAdministrationForbidden) {
		t.Fatalf("real cohort allowed: %v", err)
	}
	if _, err = pool.Exec(ctx, `UPDATE academy.cohorts SET code='qa-integration' WHERE id=$1::uuid`, cohort.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = fixtures.Enroll(ctx, academy.UserID(academyLeadUserID), academy.UserID(workflowApplicantAID), course.ID); !errors.Is(err, academy.ErrAdministrationForbidden) {
		t.Fatalf("instructor enrolled learner: %v", err)
	}
	first, err := fixtures.Enroll(ctx, academy.UserID(academyAdminUserID), academy.UserID(workflowApplicantAID), course.ID)
	if err != nil || first.Status != academy.EnrollmentStatusActive {
		t.Fatalf("fixture=%+v err=%v", first, err)
	}
	report, err := academy.NewPostgreSQLReportingStore(pool).Enrollments(ctx, course.ID, nil, 20, 0)
	if err != nil || report.Total != 1 || len(report.Items) != 1 || report.Items[0].DisplayName != string(workflowApplicantAID) {
		t.Fatalf("QA enrollment report = %+v, %v", report, err)
	}

	repeated, err := fixtures.Enroll(ctx, academy.UserID(academyAdminUserID), academy.UserID(workflowApplicantAID), course.ID)
	if err != nil || repeated.ID != first.ID {
		t.Fatalf("idempotency=%+v err=%v", repeated, err)
	}
	if _, err = fixtures.Enroll(ctx, academy.UserID(academyAdminUserID), academy.UserID(workflowApplicantBID), course.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = fixtures.Enroll(ctx, academy.UserID(academyAdminUserID), academy.UserID(workflowApplicantCID), course.ID); !errors.Is(err, academy.ErrCohortCapacityReached) {
		t.Fatalf("capacity bypass: %v", err)
	}
	var payments, events int
	if err = pool.QueryRow(ctx, `SELECT COUNT(*) FROM billing.payments`).Scan(&payments); err != nil {
		t.Fatal(err)
	}
	if payments != 0 {
		t.Fatalf("fixture created %d payments", payments)
	}
	if err = pool.QueryRow(ctx, `SELECT COUNT(*) FROM shared.outbox_events WHERE event_type='academy.qa.enrollment_fixture_created.v1'`).Scan(&events); err != nil {
		t.Fatal(err)
	}
	if events != 2 {
		t.Fatalf("QA audit events=%d", events)
	}
}

func TestDraftCohortScheduleAgainstPostgreSQL(t *testing.T) {
	db := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	ctx := context.Background()
	pool := db.OpenPool(t)
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	authorization := setupAcademyAdministrationIdentity(t, ctx, pool, base)
	service, err := academy.NewPostgreSQLAdministrationService(pool, identityAcademyAuthorizer{service: authorization})
	if err != nil {
		t.Fatal(err)
	}
	cohort, err := service.CreateCohort(ctx, academy.CreateCohortInput{ActorID: academy.UserID(academyAdminUserID), Code: "qa-schedule", Name: "QA schedule", Capacity: 2, ApplicationsOpenAt: base.Add(time.Hour), ApplicationsCloseAt: base.Add(2 * time.Hour), StartsAt: base.Add(3 * time.Hour), EndsAt: base.Add(24 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	input := academy.UpdateCohortScheduleInput{ActorID: academy.UserID(academyAdminUserID), CohortID: cohort.ID, ExpectedUpdatedAt: cohort.UpdatedAt, ApplicationsOpenAt: base.Add(-2 * time.Hour), ApplicationsCloseAt: base.Add(-time.Hour), StartsAt: base, EndsAt: base.Add(48 * time.Hour)}
	denied := input
	denied.ActorID = academy.UserID(academyLeadUserID)
	if _, err = service.UpdateCohortSchedule(ctx, denied); !errors.Is(err, academy.ErrAdministrationForbidden) {
		t.Fatalf("unauthorized schedule edit=%v", err)
	}
	updated, err := service.UpdateCohortSchedule(ctx, input)
	if err != nil || !updated.StartsAt.Equal(base) {
		t.Fatalf("schedule=%+v err=%v", updated, err)
	}
	if _, err = service.UpdateCohortSchedule(ctx, input); !errors.Is(err, academy.ErrConcurrentAdministrationUpdate) {
		t.Fatalf("stale update=%v", err)
	}
	if _, _, err = service.CreateCourse(ctx, academy.CreateCourseInput{ActorID: academy.UserID(academyAdminUserID), CohortID: cohort.ID, LeadInstructor: academy.UserID(academyLeadUserID), Code: "qa-course", Name: "QA course", TuitionAmountMinor: 100000}); err != nil {
		t.Fatal(err)
	}
	input.ExpectedUpdatedAt = updated.UpdatedAt
	if _, err = service.UpdateCohortSchedule(ctx, input); !errors.Is(err, academy.ErrAdministrationConflict) {
		t.Fatalf("existing course schedule changed=%v", err)
	}
}
