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
	workflowApplicantAID identity.UserID = "71000000-0000-4000-8000-000000000001"
	workflowApplicantBID identity.UserID = "72000000-0000-4000-8000-000000000002"
	workflowApplicantCID identity.UserID = "73000000-0000-4000-8000-000000000003"
	workflowIneligibleID identity.UserID = "74000000-0000-4000-8000-000000000004"

	workflowReviewPermissionID     identity.PermissionID = "75000000-0000-4000-8000-000000000005"
	workflowEnrollmentPermissionID identity.PermissionID = "76000000-0000-4000-8000-000000000006"

	workflowCohortID     = "77000000-0000-4000-8000-000000000007"
	workflowCourseID     = "78000000-0000-4000-8000-000000000008"
	workflowLeadID       = "79000000-0000-4000-8000-000000000009"
	workflowCurriculumID = "7a000000-0000-4000-8000-00000000000a"
	workflowReviewID     = "7b000000-0000-4000-8000-00000000000b"
)

func TestAcademyApplicationEnrollmentAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(
		t, integration.WithMigrations(migrations.Files),
	)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool := testDatabase.OpenPool(t)
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)

	authorization := setupAcademyAdministrationIdentity(t, ctx, pool, base)
	users := identity.NewUserRepository(pool)
	createWorkflowUser(t, ctx, users, workflowApplicantAID, "applicant-a@example.com", base, true)
	createWorkflowUser(t, ctx, users, workflowApplicantBID, "applicant-b@example.com", base.Add(time.Millisecond), true)
	createWorkflowUser(t, ctx, users, workflowApplicantCID, "applicant-c@example.com", base.Add(2*time.Millisecond), true)
	createWorkflowUser(t, ctx, users, workflowIneligibleID, "ineligible@example.com", base.Add(3*time.Millisecond), false)
	grantAcademyWorkflowPermissions(t, ctx, pool, base)

	cohort, course := createPublishedWorkflowCourse(
		t, ctx, pool, authorization, base,
	)
	workflowClock := &mutableAcademyClock{now: cohort.ApplicationsOpenAt.Add(time.Minute)}
	workflowIDs := &concurrentAcademyIDs{next: []string{
		"81000000-0000-4000-8000-000000000001",
		"82000000-0000-4000-8000-000000000002",
		"83000000-0000-4000-8000-000000000003",
		"84000000-0000-4000-8000-000000000004",
		"85000000-0000-4000-8000-000000000005",
		"86000000-0000-4000-8000-000000000006",
		"87000000-0000-4000-8000-000000000007",
	}}
	store := academy.NewPostgreSQLApplicationEnrollmentStore(pool)
	workflowIdentity := postgresWorkflowIdentity{
		users: users, authorization: authorization,
	}
	service, err := academy.NewApplicationEnrollmentService(
		store, workflowIdentity, workflowIDs, workflowClock,
	)
	if err != nil {
		t.Fatalf("NewApplicationEnrollmentService() error = %v", err)
	}

	applicationA := submitSameApplicationConcurrently(
		t, ctx, service, store, cohort, course,
	)
	applicationB := submitWorkflowApplication(
		t, ctx, service, workflowApplicantBID, cohort.ID, course.ID,
	)
	applicationC := submitWorkflowApplication(
		t, ctx, service, workflowApplicantCID, cohort.ID, course.ID,
	)
	_, err = service.SubmitApplication(ctx, academy.SubmitApplicationInput{
		ApplicantID: academy.UserID(workflowIneligibleID),
		CohortID:    cohort.ID, CourseID: course.ID,
	})
	if !errors.Is(err, academy.ErrApplicantNotEligible) {
		t.Fatalf("ineligible SubmitApplication() error = %v", err)
	}

	_, err = service.WithdrawApplication(ctx, academy.ApplicationMutationInput{
		ActorID: academy.UserID(workflowApplicantAID), ApplicationID: applicationC.ID,
	})
	if !errors.Is(err, academy.ErrApplicantOwnershipRequired) {
		t.Fatalf("wrong-owner WithdrawApplication() error = %v", err)
	}
	workflowClock.now = workflowClock.now.Add(time.Minute)
	withdrawn, err := service.WithdrawApplication(ctx, academy.ApplicationMutationInput{
		ActorID: academy.UserID(workflowApplicantCID), ApplicationID: applicationC.ID,
	})
	if err != nil || withdrawn.Status != academy.ApplicationStatusWithdrawn {
		t.Fatalf("WithdrawApplication() = %+v, %v", withdrawn, err)
	}

	workflowClock.now = workflowClock.now.Add(time.Minute)
	accepted, enrollment, capacityApplication := acceptAtCapacityConcurrently(
		t, ctx, service, applicationA, applicationB,
	)
	if enrollment.Status != academy.EnrollmentStatusPending || enrollment.CanAccess() {
		t.Fatalf("accepted pending enrollment = %+v", enrollment)
	}
	if accepted.ID == capacityApplication.ID {
		t.Fatalf("accepted and capacity-limited application are both %s", accepted.ID)
	}

	_, err = service.ReactivateEnrollment(ctx, academy.EnrollmentMutationInput{
		ActorID: academy.UserID(academyAdminUserID), EnrollmentID: enrollment.ID,
	})
	if !errors.Is(err, academy.ErrInvalidTransition) {
		t.Fatalf("pending ReactivateEnrollment() error = %v", err)
	}
	persistenceActivation := enrollment
	persistenceExpected := persistenceActivation.UpdatedAt
	if err := persistenceActivation.Activate(workflowClock.now.Add(time.Minute)); err != nil {
		t.Fatalf("prepare forbidden persistence activation: %v", err)
	}
	_, err = store.UpdateEnrollment(
		ctx, persistenceActivation, persistenceExpected,
		academy.UserID(academyAdminUserID),
	)
	if !errors.Is(err, academy.ErrApplicationEnrollmentConflict) {
		t.Fatalf("pending persistence activation error = %v", err)
	}

	workflowClock.now = workflowClock.now.Add(time.Minute)
	rejected, err := service.RejectApplication(ctx, academy.ApplicationMutationInput{
		ActorID:       academy.UserID(academyAdminUserID),
		ApplicationID: capacityApplication.ID,
		Reason:        "The cohort has reached its available enrollment capacity.",
	})
	if err != nil || rejected.Status != academy.ApplicationStatusRejected {
		t.Fatalf("RejectApplication() = %+v, %v", rejected, err)
	}

	active := activateEnrollmentFixture(t, ctx, pool, enrollment, workflowClock.now.Add(time.Minute))
	workflowClock.now = active.UpdatedAt.Add(time.Minute)
	staleActive := active
	suspended, err := service.SuspendEnrollment(ctx, academy.EnrollmentMutationInput{
		ActorID: academy.UserID(academyAdminUserID), EnrollmentID: active.ID,
		Reason: "Access paused during a conduct review.",
	})
	if err != nil || suspended.Status != academy.EnrollmentStatusSuspended || suspended.CanAccess() {
		t.Fatalf("SuspendEnrollment() = %+v, %v", suspended, err)
	}
	staleExpected := staleActive.UpdatedAt
	if err := staleActive.Complete(workflowClock.now.Add(time.Minute)); err != nil {
		t.Fatalf("prepare stale enrollment update: %v", err)
	}
	_, err = store.UpdateEnrollment(
		ctx, staleActive, staleExpected, academy.UserID(academyAdminUserID),
	)
	if !errors.Is(err, academy.ErrConcurrentApplicationEnrollmentUpdate) {
		t.Fatalf("stale UpdateEnrollment() error = %v", err)
	}
	workflowClock.now = suspended.UpdatedAt.Add(time.Minute)
	reactivated, err := service.ReactivateEnrollment(ctx, academy.EnrollmentMutationInput{
		ActorID: academy.UserID(academyAdminUserID), EnrollmentID: suspended.ID,
	})
	if err != nil || reactivated.Status != academy.EnrollmentStatusActive || !reactivated.CanAccess() {
		t.Fatalf("ReactivateEnrollment() = %+v, %v", reactivated, err)
	}
	workflowClock.now = reactivated.UpdatedAt.Add(time.Minute)
	completed, err := service.CompleteEnrollment(ctx, academy.EnrollmentMutationInput{
		ActorID: academy.UserID(academyAdminUserID), EnrollmentID: reactivated.ID,
	})
	if err != nil || completed.Status != academy.EnrollmentStatusCompleted || completed.CanAccess() {
		t.Fatalf("CompleteEnrollment() = %+v, %v", completed, err)
	}

	applications, err := store.ListApplicationsByCourse(ctx, course.ID, 100)
	if err != nil || len(applications) != 3 {
		t.Fatalf("ListApplicationsByCourse() count/error = %d/%v", len(applications), err)
	}
	enrollments, err := store.ListEnrollmentsByUser(ctx, completed.UserID, 100)
	if err != nil || len(enrollments) != 1 || enrollments[0].Status != academy.EnrollmentStatusCompleted {
		t.Fatalf("ListEnrollmentsByUser() = %+v, %v", enrollments, err)
	}
	reloaded, err := store.FindEnrollmentByApplication(ctx, accepted.ID)
	if err != nil || reloaded.ID != completed.ID || reloaded.Status != academy.EnrollmentStatusCompleted {
		t.Fatalf("FindEnrollmentByApplication() = %+v, %v", reloaded, err)
	}

	assertWorkflowEvents(t, ctx, pool)
}

func createWorkflowUser(
	t *testing.T,
	ctx context.Context,
	users *identity.UserRepository,
	id identity.UserID,
	email string,
	createdAt time.Time,
	active bool,
) {
	t.Helper()
	user, err := identity.NewUser(id, email, createdAt)
	if err != nil {
		t.Fatalf("NewUser(%s) error = %v", id, err)
	}
	user, err = users.Create(ctx, user)
	if err != nil {
		t.Fatalf("create workflow user %s: %v", id, err)
	}
	if !active {
		return
	}
	activatedAt := createdAt.Add(time.Second)
	user.Status = identity.UserStatusActive
	user.StatusChangedAt = activatedAt
	user.UpdatedAt = activatedAt
	if _, err := users.Update(ctx, user, createdAt); err != nil {
		t.Fatalf("activate workflow user %s: %v", id, err)
	}
}

func grantAcademyWorkflowPermissions(
	t *testing.T,
	ctx context.Context,
	pool academy.AdministrationDatabase,
	base time.Time,
) {
	t.Helper()
	repository := identity.NewAuthorizationRepository(pool)
	permissions := []identity.Permission{
		{
			ID: workflowReviewPermissionID, Key: academy.PermissionApplicationReview,
			Name: "Review Academy applications", Description: "Accepts and rejects Academy applications.",
			CreatedAt: base, UpdatedAt: base,
		},
		{
			ID: workflowEnrollmentPermissionID, Key: academy.PermissionEnrollmentAdminister,
			Name: "Administer Academy enrollments", Description: "Controls post-activation Academy access.",
			CreatedAt: base, UpdatedAt: base,
		},
	}
	for _, permission := range permissions {
		if _, err := repository.CreatePermission(ctx, permission); err != nil {
			t.Fatalf("create workflow permission %s: %v", permission.Key, err)
		}
		if _, err := repository.GrantPermission(ctx, identity.RolePermission{
			RoleID: academyAdminRoleID, PermissionID: permission.ID,
			GrantedAt: base.Add(2 * time.Second),
		}); err != nil {
			t.Fatalf("grant workflow permission %s: %v", permission.Key, err)
		}
	}
}

func createPublishedWorkflowCourse(
	t *testing.T,
	ctx context.Context,
	pool academy.AdministrationDatabase,
	authorization *identity.AuthorizationService,
	base time.Time,
) (academy.Cohort, academy.Course) {
	t.Helper()
	clock := &mutableAcademyClock{now: base.Add(10 * time.Minute)}
	ids := &sequenceAcademyIDs{ids: []string{
		workflowCohortID, workflowCourseID, workflowLeadID,
		workflowCurriculumID, workflowReviewID,
	}}
	service, err := academy.NewAdministrationService(
		academy.NewPostgreSQLAdministrationStore(pool),
		identityAcademyAuthorizer{service: authorization}, ids, clock,
	)
	if err != nil {
		t.Fatalf("NewAdministrationService() error = %v", err)
	}
	cohort, err := service.CreateCohort(ctx, academy.CreateCohortInput{
		ActorID: academy.UserID(academyAdminUserID),
		Code:    "workflow-cohort", Name: "Workflow Cohort", Capacity: 1,
		ApplicationsOpenAt:  base.Add(30 * time.Minute),
		ApplicationsCloseAt: base.Add(7 * 24 * time.Hour),
		StartsAt:            base.Add(8 * 24 * time.Hour),
		EndsAt:              base.Add(90 * 24 * time.Hour),
	})
	if err != nil {
		t.Fatalf("CreateCohort() error = %v", err)
	}
	clock.now = clock.now.Add(time.Minute)
	course, _, err := service.CreateCourse(ctx, academy.CreateCourseInput{
		ActorID: academy.UserID(academyAdminUserID), CohortID: cohort.ID,
		LeadInstructor: academy.UserID(academyLeadUserID),
		Code:           "devops", Name: "DevOps Engineering",
	})
	if err != nil {
		t.Fatalf("CreateCourse() error = %v", err)
	}
	clock.now = clock.now.Add(time.Minute)
	version, err := service.CreateCurriculum(ctx, academy.CreateCurriculumInput{
		ActorID: academy.UserID(academyLeadUserID), CourseID: course.ID,
	})
	if err != nil {
		t.Fatalf("CreateCurriculum() error = %v", err)
	}
	clock.now = clock.now.Add(time.Minute)
	version, err = service.SubmitCurriculum(ctx, academy.CurriculumMutationInput{
		ActorID: academy.UserID(academyLeadUserID), VersionID: version.ID,
	})
	if err != nil {
		t.Fatalf("SubmitCurriculum() error = %v", err)
	}
	clock.now = clock.now.Add(time.Minute)
	version, _, err = service.ApproveCurriculum(ctx, academy.CurriculumMutationInput{
		ActorID: academy.UserID(academyAdminUserID), VersionID: version.ID,
	})
	if err != nil {
		t.Fatalf("ApproveCurriculum() error = %v", err)
	}
	clock.now = clock.now.Add(time.Minute)
	course, err = service.PublishCourse(ctx, academy.CourseCurriculumInput{
		ActorID: academy.UserID(academyAdminUserID), CourseID: course.ID, VersionID: version.ID,
	})
	if err != nil {
		t.Fatalf("PublishCourse() error = %v", err)
	}
	clock.now = cohort.ApplicationsOpenAt
	cohort, err = service.OpenCohortApplications(ctx, academy.CohortMutationInput{
		ActorID: academy.UserID(academyAdminUserID), CohortID: cohort.ID,
	})
	if err != nil {
		t.Fatalf("OpenCohortApplications() error = %v", err)
	}
	return cohort, course
}

func submitSameApplicationConcurrently(
	t *testing.T,
	ctx context.Context,
	service *academy.ApplicationEnrollmentService,
	store *academy.PostgreSQLApplicationEnrollmentStore,
	cohort academy.Cohort,
	course academy.Course,
) academy.Application {
	t.Helper()
	start := make(chan struct{})
	errorsByWorker := make(chan error, 2)
	var wait sync.WaitGroup
	for range 2 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			_, err := service.SubmitApplication(ctx, academy.SubmitApplicationInput{
				ApplicantID: academy.UserID(workflowApplicantAID),
				CohortID:    cohort.ID, CourseID: course.ID,
			})
			errorsByWorker <- err
		}()
	}
	close(start)
	wait.Wait()
	close(errorsByWorker)
	successes := 0
	duplicates := 0
	for err := range errorsByWorker {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, academy.ErrApplicationAlreadyExists):
			duplicates++
		default:
			t.Fatalf("concurrent SubmitApplication() error = %v", err)
		}
	}
	if successes != 1 || duplicates != 1 {
		t.Fatalf("concurrent submission successes/duplicates = %d/%d", successes, duplicates)
	}
	applications, err := store.ListApplicationsByApplicant(
		ctx, academy.UserID(workflowApplicantAID), 10,
	)
	if err != nil || len(applications) != 1 {
		t.Fatalf("applicant A applications = %+v, %v", applications, err)
	}
	return applications[0]
}

func submitWorkflowApplication(
	t *testing.T,
	ctx context.Context,
	service *academy.ApplicationEnrollmentService,
	applicant identity.UserID,
	cohortID academy.CohortID,
	courseID academy.CourseID,
) academy.Application {
	t.Helper()
	application, err := service.SubmitApplication(ctx, academy.SubmitApplicationInput{
		ApplicantID: academy.UserID(applicant), CohortID: cohortID, CourseID: courseID,
	})
	if err != nil {
		t.Fatalf("SubmitApplication(%s) error = %v", applicant, err)
	}
	return application
}

func acceptAtCapacityConcurrently(
	t *testing.T,
	ctx context.Context,
	service *academy.ApplicationEnrollmentService,
	first academy.Application,
	second academy.Application,
) (academy.Application, academy.Enrollment, academy.Application) {
	t.Helper()
	type result struct {
		application academy.Application
		enrollment  academy.Enrollment
		err         error
		input       academy.Application
	}
	start := make(chan struct{})
	results := make(chan result, 2)
	var wait sync.WaitGroup
	for _, application := range []academy.Application{first, second} {
		application := application
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			accepted, enrollment, err := service.AcceptApplication(
				ctx, academy.ApplicationMutationInput{
					ActorID:       academy.UserID(academyAdminUserID),
					ApplicationID: application.ID,
				},
			)
			results <- result{application: accepted, enrollment: enrollment, err: err, input: application}
		}()
	}
	close(start)
	wait.Wait()
	close(results)
	var accepted academy.Application
	var enrollment academy.Enrollment
	var capacityApplication academy.Application
	for result := range results {
		switch {
		case result.err == nil:
			accepted = result.application
			enrollment = result.enrollment
		case errors.Is(result.err, academy.ErrCohortCapacityReached):
			capacityApplication = result.input
		default:
			t.Fatalf("concurrent AcceptApplication() error = %v", result.err)
		}
	}
	if accepted.ID == "" || enrollment.ID == "" || capacityApplication.ID == "" {
		t.Fatalf("capacity results accepted/enrollment/limited = %+v/%+v/%+v", accepted, enrollment, capacityApplication)
	}
	return accepted, enrollment, capacityApplication
}

func activateEnrollmentFixture(
	t *testing.T,
	ctx context.Context,
	pool academy.AdministrationDatabase,
	enrollment academy.Enrollment,
	at time.Time,
) academy.Enrollment {
	t.Helper()
	if _, err := pool.Exec(ctx, `
		UPDATE academy.enrollments
		SET status = 'active', status_changed_at = $2,
		    activated_at = $2, updated_at = $2
		WHERE id = $1::uuid`, enrollment.ID, at); err != nil {
		t.Fatalf("activate enrollment fixture: %v", err)
	}
	reloaded, err := academy.NewPostgreSQLApplicationEnrollmentStore(pool).FindEnrollment(ctx, enrollment.ID)
	if err != nil || reloaded.Status != academy.EnrollmentStatusActive || !reloaded.CanAccess() {
		t.Fatalf("activated enrollment fixture = %+v, %v", reloaded, err)
	}
	return reloaded
}

func assertWorkflowEvents(
	t *testing.T,
	ctx context.Context,
	pool academy.AdministrationDatabase,
) {
	t.Helper()
	rows, err := pool.Query(ctx, `
		SELECT event_type, payload
		FROM shared.outbox_events
		WHERE event_type = ANY($1::text[])
		ORDER BY occurred_at, id`, []string{
		academy.AcademyApplicationSubmittedEventType,
		academy.AcademyApplicationStatusChangedEventType,
		academy.AcademyEnrollmentCreatedEventType,
		academy.AcademyEnrollmentStatusChangedEventType,
	})
	if err != nil {
		t.Fatalf("query Academy workflow events: %v", err)
	}
	defer rows.Close()
	counts := make(map[string]int)
	total := 0
	for rows.Next() {
		var eventType string
		var payload []byte
		if err := rows.Scan(&eventType, &payload); err != nil {
			t.Fatalf("scan Academy workflow event: %v", err)
		}
		total++
		counts[eventType]++
		if strings.Contains(string(payload), "@") {
			t.Errorf("workflow event %q contains email-like data: %s", eventType, payload)
		}
		var decoded map[string]any
		if err := json.Unmarshal(payload, &decoded); err != nil {
			t.Fatalf("decode workflow event %q: %v", eventType, err)
		}
		if decoded["actorId"] == nil || decoded["operation"] == nil || decoded["status"] == nil {
			t.Errorf("workflow event %q missing bounded metadata: %#v", eventType, decoded)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate Academy workflow events: %v", err)
	}
	want := map[string]int{
		academy.AcademyApplicationSubmittedEventType:     3,
		academy.AcademyApplicationStatusChangedEventType: 3,
		academy.AcademyEnrollmentCreatedEventType:        1,
		academy.AcademyEnrollmentStatusChangedEventType:  3,
	}
	if total != 10 {
		t.Errorf("workflow event total = %d, want 10", total)
	}
	for eventType, count := range want {
		if counts[eventType] != count {
			t.Errorf("workflow event %q count = %d, want %d", eventType, counts[eventType], count)
		}
	}
}

type postgresWorkflowIdentity struct {
	users         *identity.UserRepository
	authorization *identity.AuthorizationService
}

func (adapter postgresWorkflowIdentity) IsActiveUser(
	ctx context.Context,
	userID academy.UserID,
) (bool, error) {
	user, err := adapter.users.FindByID(ctx, identity.UserID(userID))
	if errors.Is(err, identity.ErrUserNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return user.CanAuthenticate(), nil
}

func (adapter postgresWorkflowIdentity) HasPermission(
	ctx context.Context,
	userID academy.UserID,
	permission string,
) (bool, error) {
	return adapter.authorization.HasPermission(ctx, identity.UserID(userID), permission)
}

type concurrentAcademyIDs struct {
	mu    sync.Mutex
	next  []string
	index int
}

func (generator *concurrentAcademyIDs) NewID() (string, error) {
	generator.mu.Lock()
	defer generator.mu.Unlock()
	if generator.index >= len(generator.next) {
		return "88000000-0000-4000-8000-000000000008", nil
	}
	id := generator.next[generator.index]
	generator.index++
	return id, nil
}
