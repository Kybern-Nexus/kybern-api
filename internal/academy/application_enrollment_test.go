package academy

import (
	"context"
	"errors"
	"testing"
	"time"
)

const (
	workflowApplicationID ApplicationID = "51000000-0000-4000-8000-000000000001"
	workflowEnrollmentID  EnrollmentID  = "52000000-0000-4000-8000-000000000002"
	workflowAdminID       UserID        = "53000000-0000-4000-8000-000000000003"
	workflowOtherUserID   UserID        = "54000000-0000-4000-8000-000000000004"
)

func TestSubmitApplicationRequiresActiveApplicantAndPersistsSelection(t *testing.T) {
	cohort := newTestCohort(t)
	requireNoError(t, cohort.OpenApplications(cohort.CreatedAt.Add(time.Minute)))
	course := newPublishedTestCourse(t)
	clock := administrationClockStub{now: cohort.ApplicationsOpenAt}
	store := &applicationEnrollmentStoreStub{cohort: cohort, course: course}
	identity := &applicationEnrollmentIdentityStub{active: map[UserID]bool{testApplicantID: true}}
	service := newApplicationEnrollmentServiceForTest(
		t, store, identity,
		[]string{string(workflowApplicationID)}, clock,
	)

	application, err := service.SubmitApplication(context.Background(), SubmitApplicationInput{
		ApplicantID: testApplicantID,
		CohortID:    cohort.ID,
		CourseID:    course.ID,
	})
	if err != nil {
		t.Fatalf("SubmitApplication() error = %v", err)
	}
	if application.ID != workflowApplicationID ||
		application.ApplicantUserID != testApplicantID ||
		application.CohortID != cohort.ID || application.CourseID != course.ID ||
		application.Status != ApplicationStatusSubmitted || store.createApplicationCalls != 1 {
		t.Fatalf("SubmitApplication() = %+v, create calls = %d", application, store.createApplicationCalls)
	}
	if identity.activeRequests != 1 || identity.permissionRequests != 0 {
		t.Fatalf("Identity requests active/permission = %d/%d", identity.activeRequests, identity.permissionRequests)
	}

	identity.active[testApplicantID] = false
	_, err = service.SubmitApplication(context.Background(), SubmitApplicationInput{
		ApplicantID: testApplicantID, CohortID: cohort.ID, CourseID: course.ID,
	})
	if !errors.Is(err, ErrApplicantNotEligible) || store.createApplicationCalls != 1 {
		t.Fatalf("ineligible SubmitApplication() error = %v, creates = %d", err, store.createApplicationCalls)
	}
}

func TestWithdrawApplicationRequiresApplicantOwnership(t *testing.T) {
	application := newTestApplication(t)
	store := &applicationEnrollmentStoreStub{application: application}
	service := newApplicationEnrollmentServiceForTest(
		t, store, &applicationEnrollmentIdentityStub{}, nil,
		administrationClockStub{now: application.UpdatedAt.Add(time.Minute)},
	)

	_, err := service.WithdrawApplication(context.Background(), ApplicationMutationInput{
		ActorID: workflowOtherUserID, ApplicationID: application.ID,
	})
	if !errors.Is(err, ErrApplicantOwnershipRequired) || store.updateApplicationCalls != 0 {
		t.Fatalf("wrong-owner WithdrawApplication() error = %v, updates = %d", err, store.updateApplicationCalls)
	}

	withdrawn, err := service.WithdrawApplication(context.Background(), ApplicationMutationInput{
		ActorID: application.ApplicantUserID, ApplicationID: application.ID,
	})
	if err != nil {
		t.Fatalf("WithdrawApplication() error = %v", err)
	}
	if withdrawn.Status != ApplicationStatusWithdrawn || withdrawn.WithdrawnAt == nil || store.updateApplicationCalls != 1 {
		t.Fatalf("WithdrawApplication() = %+v, updates = %d", withdrawn, store.updateApplicationCalls)
	}
}

func TestAcceptApplicationRequiresPermissionAndCreatesPendingEnrollment(t *testing.T) {
	application := newTestApplication(t)
	store := &applicationEnrollmentStoreStub{application: application}
	identity := &applicationEnrollmentIdentityStub{permissions: map[string]bool{
		permissionDecisionKey(workflowAdminID, PermissionApplicationReview): true,
	}}
	clock := administrationClockStub{now: application.UpdatedAt.Add(time.Minute)}
	service := newApplicationEnrollmentServiceForTest(
		t, store, identity, []string{string(workflowEnrollmentID)}, clock,
	)

	accepted, enrollment, err := service.AcceptApplication(
		context.Background(),
		ApplicationMutationInput{ActorID: workflowAdminID, ApplicationID: application.ID},
	)
	if err != nil {
		t.Fatalf("AcceptApplication() error = %v", err)
	}
	if accepted.Status != ApplicationStatusAccepted ||
		enrollment.ID != workflowEnrollmentID ||
		enrollment.ApplicationID != accepted.ID ||
		enrollment.Status != EnrollmentStatusPending || enrollment.CanAccess() ||
		store.acceptApplicationCalls != 1 || identity.lastPermission != PermissionApplicationReview {
		t.Fatalf("AcceptApplication() = %+v, %+v", accepted, enrollment)
	}

	deniedStore := &applicationEnrollmentStoreStub{application: application}
	denied := newApplicationEnrollmentServiceForTest(
		t, deniedStore, &applicationEnrollmentIdentityStub{},
		[]string{string(workflowEnrollmentID)}, clock,
	)
	_, _, err = denied.AcceptApplication(context.Background(), ApplicationMutationInput{
		ActorID: workflowAdminID, ApplicationID: application.ID,
	})
	if !errors.Is(err, ErrApplicationEnrollmentForbidden) || deniedStore.findApplicationCalls != 0 {
		t.Fatalf("denied AcceptApplication() error = %v, finds = %d", err, deniedStore.findApplicationCalls)
	}
}

func TestRejectApplicationRequiresReasonAndPermission(t *testing.T) {
	application := newTestApplication(t)
	store := &applicationEnrollmentStoreStub{application: application}
	identity := &applicationEnrollmentIdentityStub{permissions: map[string]bool{
		permissionDecisionKey(workflowAdminID, PermissionApplicationReview): true,
	}}
	service := newApplicationEnrollmentServiceForTest(
		t, store, identity, nil,
		administrationClockStub{now: application.UpdatedAt.Add(time.Minute)},
	)

	_, err := service.RejectApplication(context.Background(), ApplicationMutationInput{
		ActorID: workflowAdminID, ApplicationID: application.ID,
	})
	assertInvalidAcademyField(t, err, "decision_reason")
	if store.updateApplicationCalls != 0 {
		t.Fatalf("invalid rejection updates = %d", store.updateApplicationCalls)
	}

	rejected, err := service.RejectApplication(context.Background(), ApplicationMutationInput{
		ActorID: workflowAdminID, ApplicationID: application.ID,
		Reason: "Prerequisites were not demonstrated.",
	})
	if err != nil {
		t.Fatalf("RejectApplication() error = %v", err)
	}
	if rejected.Status != ApplicationStatusRejected || rejected.DecisionReason == "" {
		t.Fatalf("RejectApplication() = %+v", rejected)
	}
}

func TestEnrollmentAdministrationCannotBypassPaymentActivation(t *testing.T) {
	pending := newTestEnrollment(t)
	store := &applicationEnrollmentStoreStub{enrollment: pending}
	identity := &applicationEnrollmentIdentityStub{permissions: map[string]bool{
		permissionDecisionKey(workflowAdminID, PermissionEnrollmentAdminister): true,
	}}
	service := newApplicationEnrollmentServiceForTest(
		t, store, identity, nil,
		administrationClockStub{now: pending.UpdatedAt.Add(time.Minute)},
	)

	_, err := service.ReactivateEnrollment(context.Background(), EnrollmentMutationInput{
		ActorID: workflowAdminID, EnrollmentID: pending.ID,
	})
	if !errors.Is(err, ErrInvalidTransition) || store.updateEnrollmentCalls != 0 {
		t.Fatalf("pending ReactivateEnrollment() error = %v, updates = %d", err, store.updateEnrollmentCalls)
	}
}

func TestEnrollmentAdministrationCancelsPendingEnrollment(t *testing.T) {
	pending := newTestEnrollment(t)
	store := &applicationEnrollmentStoreStub{enrollment: pending}
	identity := &applicationEnrollmentIdentityStub{permissions: map[string]bool{
		permissionDecisionKey(workflowAdminID, PermissionEnrollmentAdminister): true,
	}}
	service := newApplicationEnrollmentServiceForTest(
		t, store, identity, nil,
		administrationClockStub{now: pending.UpdatedAt.Add(time.Minute)},
	)

	cancelled, err := service.CancelEnrollment(context.Background(), EnrollmentMutationInput{
		ActorID: workflowAdminID, EnrollmentID: pending.ID,
		Reason: "The learner declined the offered place.",
	})
	if err != nil || cancelled.Status != EnrollmentStatusCancelled || cancelled.CancelledAt == nil {
		t.Fatalf("CancelEnrollment() = %+v, %v", cancelled, err)
	}
}

func TestEnrollmentAdministrationLifecycle(t *testing.T) {
	enrollment := newTestEnrollment(t)
	requireNoError(t, enrollment.Activate(enrollment.UpdatedAt.Add(time.Minute)))
	identity := &applicationEnrollmentIdentityStub{permissions: map[string]bool{
		permissionDecisionKey(workflowAdminID, PermissionEnrollmentAdminister): true,
	}}
	clock := &mutableWorkflowClock{now: enrollment.UpdatedAt.Add(time.Minute)}
	store := &applicationEnrollmentStoreStub{enrollment: enrollment}
	service := newApplicationEnrollmentServiceForTest(t, store, identity, nil, clock)

	suspended, err := service.SuspendEnrollment(context.Background(), EnrollmentMutationInput{
		ActorID: workflowAdminID, EnrollmentID: enrollment.ID,
		Reason: "Access paused during conduct review.",
	})
	if err != nil || suspended.Status != EnrollmentStatusSuspended || suspended.CanAccess() {
		t.Fatalf("SuspendEnrollment() = %+v, %v", suspended, err)
	}
	clock.now = suspended.UpdatedAt.Add(time.Minute)
	reactivated, err := service.ReactivateEnrollment(context.Background(), EnrollmentMutationInput{
		ActorID: workflowAdminID, EnrollmentID: suspended.ID,
	})
	if err != nil || reactivated.Status != EnrollmentStatusActive || !reactivated.CanAccess() {
		t.Fatalf("ReactivateEnrollment() = %+v, %v", reactivated, err)
	}
	clock.now = reactivated.UpdatedAt.Add(time.Minute)
	completed, err := service.CompleteEnrollment(context.Background(), EnrollmentMutationInput{
		ActorID: workflowAdminID, EnrollmentID: reactivated.ID,
	})
	if err != nil || completed.Status != EnrollmentStatusCompleted || completed.CanAccess() {
		t.Fatalf("CompleteEnrollment() = %+v, %v", completed, err)
	}
	if store.updateEnrollmentCalls != 3 || identity.lastPermission != PermissionEnrollmentAdminister {
		t.Fatalf("lifecycle updates/permission = %d/%s", store.updateEnrollmentCalls, identity.lastPermission)
	}
}

func newApplicationEnrollmentServiceForTest(
	t *testing.T,
	store ApplicationEnrollmentStore,
	identity ApplicationEnrollmentIdentity,
	ids []string,
	clock AdministrationClock,
) *ApplicationEnrollmentService {
	t.Helper()
	service, err := NewApplicationEnrollmentService(
		store, identity, &academyIDGeneratorStub{ids: ids}, clock,
	)
	if err != nil {
		t.Fatalf("NewApplicationEnrollmentService() error = %v", err)
	}
	return service
}

type applicationEnrollmentIdentityStub struct {
	active             map[UserID]bool
	permissions        map[string]bool
	err                error
	activeRequests     int
	permissionRequests int
	lastPermission     string
}

func (stub *applicationEnrollmentIdentityStub) IsActiveUser(
	_ context.Context,
	userID UserID,
) (bool, error) {
	stub.activeRequests++
	if stub.err != nil {
		return false, stub.err
	}
	return stub.active[userID], nil
}

func (stub *applicationEnrollmentIdentityStub) HasPermission(
	_ context.Context,
	userID UserID,
	permission string,
) (bool, error) {
	stub.permissionRequests++
	stub.lastPermission = permission
	if stub.err != nil {
		return false, stub.err
	}
	return stub.permissions[permissionDecisionKey(userID, permission)], nil
}

type applicationEnrollmentStoreStub struct {
	ApplicationEnrollmentStore
	cohort                 Cohort
	course                 Course
	application            Application
	enrollment             Enrollment
	createApplicationCalls int
	findApplicationCalls   int
	updateApplicationCalls int
	acceptApplicationCalls int
	updateEnrollmentCalls  int
}

func (stub *applicationEnrollmentStoreStub) FindCohort(context.Context, CohortID) (Cohort, error) {
	return stub.cohort, nil
}

func (stub *applicationEnrollmentStoreStub) FindCourse(context.Context, CourseID) (Course, error) {
	return stub.course, nil
}

func (stub *applicationEnrollmentStoreStub) CreateApplication(
	_ context.Context,
	application Application,
	_ time.Time,
	_ time.Time,
) (Application, error) {
	stub.createApplicationCalls++
	stub.application = application
	return application, nil
}

func (stub *applicationEnrollmentStoreStub) FindApplication(
	context.Context,
	ApplicationID,
) (Application, error) {
	stub.findApplicationCalls++
	return stub.application, nil
}

func (stub *applicationEnrollmentStoreStub) UpdateApplication(
	_ context.Context,
	application Application,
	_ time.Time,
	_ UserID,
) (Application, error) {
	stub.updateApplicationCalls++
	stub.application = application
	return application, nil
}

func (stub *applicationEnrollmentStoreStub) AcceptApplication(
	_ context.Context,
	application Application,
	enrollment Enrollment,
	_ time.Time,
	_ UserID,
) (Application, Enrollment, error) {
	stub.acceptApplicationCalls++
	stub.application = application
	stub.enrollment = enrollment
	return application, enrollment, nil
}

func (stub *applicationEnrollmentStoreStub) FindEnrollment(
	context.Context,
	EnrollmentID,
) (Enrollment, error) {
	return stub.enrollment, nil
}

func (stub *applicationEnrollmentStoreStub) UpdateEnrollment(
	_ context.Context,
	enrollment Enrollment,
	_ time.Time,
	_ UserID,
) (Enrollment, error) {
	stub.updateEnrollmentCalls++
	stub.enrollment = enrollment
	return enrollment, nil
}

type mutableWorkflowClock struct{ now time.Time }

func (clock *mutableWorkflowClock) Now() time.Time { return clock.now }
