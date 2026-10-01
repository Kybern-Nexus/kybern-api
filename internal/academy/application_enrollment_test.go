package academy

import (
	"context"
	"errors"
	"testing"
	"time"
)

const (
	workflowApplicationID        ApplicationID        = "51000000-0000-4000-8000-000000000001"
	workflowProfileID            ApplicationProfileID = "51000000-0000-4000-8000-000000000002"
	workflowReservationID        SeatReservationID    = "51000000-0000-4000-8000-000000000003"
	workflowRenewedReservationID SeatReservationID    = "51000000-0000-4000-8000-000000000004"
	workflowEnrollmentID         EnrollmentID         = "52000000-0000-4000-8000-000000000002"
	workflowBillingEventID       BillingEventID       = "52000000-0000-4000-8000-000000000003"
	workflowAdminID              UserID               = "53000000-0000-4000-8000-000000000003"
	workflowOtherUserID          UserID               = "54000000-0000-4000-8000-000000000004"
)

func validApplicationProfileInput() ApplicationProfileInput {
	return ApplicationProfileInput{
		FirstName: "Ada", LastName: "Okafor", Phone: "+2348000000000",
		CurrentRole: "Support engineer", LearningGoal: "Become a production-ready cloud engineer.",
		ExperienceLevel: "beginner", HasLaptop: boolPointer(true),
	}
}

func boolPointer(value bool) *bool { return &value }

func TestSubmitApplicationAcceptsPendingOrActiveEligibleApplicantAndHoldsSeat(t *testing.T) {
	cohort := newTestCohort(t)
	requireNoError(t, cohort.OpenApplications(cohort.CreatedAt.Add(time.Minute)))
	course := newPublishedTestCourse(t)
	store := &applicationEnrollmentStoreStub{cohort: cohort, course: course}
	identity := &applicationEnrollmentIdentityStub{eligible: map[UserID]bool{testApplicantID: true}}
	service := newApplicationEnrollmentServiceForTest(t, store, identity, []string{
		string(workflowApplicationID), string(workflowProfileID), string(workflowReservationID),
	}, administrationClockStub{now: cohort.ApplicationsOpenAt})

	submission, err := service.SubmitApplication(context.Background(), SubmitApplicationInput{
		ApplicantID: testApplicantID, CohortID: cohort.ID, CourseID: course.ID,
		Profile: validApplicationProfileInput(),
	})
	if err != nil {
		t.Fatalf("SubmitApplication() error = %v", err)
	}
	if submission.Application.Status != ApplicationStatusPaymentPending ||
		submission.Profile.ApplicationID != submission.Application.ID ||
		submission.Reservation.Status != SeatReservationStatusHeld ||
		submission.Reservation.ApplicationID != submission.Application.ID ||
		submission.Application.SubmittedAt == nil ||
		!submission.Reservation.ExpiresAt.Equal(submission.Application.SubmittedAt.Add(defaultSeatReservationDuration)) ||
		store.createApplicationCalls != 1 || store.submitApplicationCalls != 1 || identity.eligibilityRequests != 2 || identity.permissionRequests != 0 {
		t.Fatalf("SubmitApplication() = %+v", submission)
	}

	replayed, err := service.SubmitApplication(context.Background(), SubmitApplicationInput{
		ApplicantID: testApplicantID, CohortID: cohort.ID, CourseID: course.ID,
		Profile: validApplicationProfileInput(),
	})
	if err != nil || replayed.Application.ID != submission.Application.ID ||
		store.createApplicationCalls != 1 || store.submitApplicationCalls != 1 || identity.eligibilityRequests != 2 {
		t.Fatalf("idempotent SubmitApplication() = %+v, %v", replayed, err)
	}
}

func TestApplicationDraftAutosavesAndCannotReserveBeforeProfileIsComplete(t *testing.T) {
	cohort := newTestCohort(t)
	requireNoError(t, cohort.OpenApplications(cohort.CreatedAt.Add(time.Minute)))
	course := newPublishedTestCourse(t)
	store := &applicationEnrollmentStoreStub{cohort: cohort, course: course}
	identity := &applicationEnrollmentIdentityStub{eligible: map[UserID]bool{testApplicantID: true}}
	service := newApplicationEnrollmentServiceForTest(t, store, identity, []string{
		string(workflowApplicationID), string(workflowProfileID),
	}, administrationClockStub{now: cohort.ApplicationsOpenAt})

	started, err := service.StartOrResumeApplication(context.Background(), StartOrResumeApplicationInput{
		ApplicantID: testApplicantID, CohortID: cohort.ID, CourseID: course.ID,
	})
	if err != nil || started.NextAction != ApplicationNextActionCompleteForm || len(started.MissingFields) != 7 {
		t.Fatalf("StartOrResumeApplication() = %+v, %v", started, err)
	}
	partial, err := service.SaveApplicationDraft(context.Background(), SaveApplicationDraftInput{
		ActorID: testApplicantID, ApplicationID: started.Application.ID,
		Profile: ApplicationProfileInput{FirstName: "Ada", LastName: "Okafor"},
	})
	if err != nil || partial.Profile.FirstName != "Ada" || len(partial.MissingFields) != 5 ||
		store.submitApplicationCalls != 0 {
		t.Fatalf("SaveApplicationDraft() = %+v, %v", partial, err)
	}
	_, err = service.SubmitApplicationForPayment(context.Background(), ApplicationMutationInput{
		ActorID: testApplicantID, ApplicationID: started.Application.ID,
	})
	if !errors.Is(err, ErrInvalidModel) || store.submitApplicationCalls != 0 {
		t.Fatalf("incomplete SubmitApplicationForPayment() error = %v", err)
	}
	complete, err := service.SaveApplicationDraft(context.Background(), SaveApplicationDraftInput{
		ActorID: testApplicantID, ApplicationID: started.Application.ID, Profile: validApplicationProfileInput(),
	})
	if err != nil || complete.NextAction != ApplicationNextActionContinueToPayment || len(complete.MissingFields) != 0 {
		t.Fatalf("complete SaveApplicationDraft() = %+v, %v", complete, err)
	}
	identity.eligible[testApplicantID] = false
	_, err = service.SubmitApplicationForPayment(context.Background(), ApplicationMutationInput{
		ActorID: testApplicantID, ApplicationID: started.Application.ID,
	})
	if !errors.Is(err, ErrApplicantNotEligible) || store.submitApplicationCalls != 0 {
		t.Fatalf("ineligible SubmitApplicationForPayment() error = %v", err)
	}
	resumed, err := service.StartOrResumeApplication(context.Background(), StartOrResumeApplicationInput{
		ApplicantID: testApplicantID, CohortID: cohort.ID, CourseID: course.ID,
	})
	if err != nil || resumed.Application.ID != started.Application.ID || resumed.Profile.FirstName != "Ada" {
		t.Fatalf("resumed application = %+v, %v", resumed, err)
	}
}

func TestAbandonedApplicationRequiresExplicitEligibleRestartAndPreservesProfile(t *testing.T) {
	cohort := newTestCohort(t)
	requireNoError(t, cohort.OpenApplications(cohort.CreatedAt.Add(time.Minute)))
	course := newPublishedTestCourse(t)
	startedAt := cohort.ApplicationsOpenAt
	application, err := NewApplicationDraft(workflowApplicationID, cohort, course, testApplicantID, startedAt)
	if err != nil {
		t.Fatalf("NewApplicationDraft() error = %v", err)
	}
	profile, err := NewApplicationProfile(workflowProfileID, application, validApplicationProfileInput(), startedAt)
	if err != nil {
		t.Fatalf("NewApplicationProfile() error = %v", err)
	}
	abandonedAt := startedAt.Add(time.Hour)
	requireNoError(t, application.Abandon(abandonedAt))
	store := &applicationEnrollmentStoreStub{cohort: cohort, course: course, application: application, profile: profile}
	identity := &applicationEnrollmentIdentityStub{eligible: map[UserID]bool{testApplicantID: true}}
	service := newApplicationEnrollmentServiceForTest(t, store, identity, nil, administrationClockStub{now: abandonedAt.Add(time.Minute)})

	progress, err := service.StartOrResumeApplication(context.Background(), StartOrResumeApplicationInput{
		ApplicantID: testApplicantID, CohortID: cohort.ID, CourseID: course.ID,
	})
	if err != nil || progress.NextAction != ApplicationNextActionRestartApplication || progress.Profile.FirstName != "Ada" {
		t.Fatalf("abandoned progress = %+v, %v", progress, err)
	}
	restarted, err := service.RestartAbandonedApplication(context.Background(), ApplicationMutationInput{
		ActorID: testApplicantID, ApplicationID: application.ID,
	})
	if err != nil || restarted.Application.Status != ApplicationStatusDraft ||
		restarted.NextAction != ApplicationNextActionContinueToPayment || len(restarted.MissingFields) != 0 ||
		restarted.Profile.FirstName != "Ada" || restarted.Profile.LastName != "Okafor" ||
		store.restartApplicationCalls != 1 {
		t.Fatalf("RestartAbandonedApplication() = %+v, %v", restarted, err)
	}
}

func TestConfirmApplicationPaymentUsesSettlementTimeAndIsIdempotent(t *testing.T) {
	application, reservation := newTestPendingApplicationReservation(t)
	store := &applicationEnrollmentStoreStub{application: application, reservation: reservation}
	paidAt := application.UpdatedAt.Add(time.Minute)
	service := newApplicationEnrollmentServiceForTest(t, store, &applicationEnrollmentIdentityStub{},
		[]string{string(workflowEnrollmentID)}, administrationClockStub{now: reservation.ExpiresAt.Add(time.Hour)})

	confirmed, enrollment, err := service.ConfirmApplicationPayment(context.Background(), ConfirmApplicationPaymentInput{
		ApplicationID: application.ID, BillingEventID: workflowBillingEventID,
		PayerUserID: application.ApplicantUserID, PaidAt: paidAt,
	})
	if err != nil {
		t.Fatalf("ConfirmApplicationPayment() error = %v", err)
	}
	if confirmed.Status != ApplicationStatusSeatConfirmed || enrollment.Status != EnrollmentStatusPending ||
		enrollment.CanAccess() || !enrollment.CreatedAt.Equal(paidAt) ||
		store.confirmPaymentCalls != 1 || store.identityPermissionCalls != 0 {
		t.Fatalf("ConfirmApplicationPayment() = %+v, %+v", confirmed, enrollment)
	}

	replayed, replayedEnrollment, err := service.ConfirmApplicationPayment(context.Background(), ConfirmApplicationPaymentInput{
		ApplicationID: application.ID, BillingEventID: workflowBillingEventID,
		PayerUserID: application.ApplicantUserID, PaidAt: paidAt,
	})
	if err != nil || replayed.ID != confirmed.ID || replayedEnrollment.ID != enrollment.ID || store.confirmPaymentCalls != 1 {
		t.Fatalf("idempotent replay = %+v, %+v, %v", replayed, replayedEnrollment, err)
	}

	_, _, err = service.ConfirmApplicationPayment(context.Background(), ConfirmApplicationPaymentInput{
		ApplicationID: application.ID, BillingEventID: "52000000-0000-4000-8000-000000000099",
		PayerUserID: application.ApplicantUserID, PaidAt: paidAt,
	})
	if !errors.Is(err, ErrApplicationEnrollmentConflict) {
		t.Fatalf("different billing event error = %v", err)
	}
}

func TestConfirmApplicationPaymentRejectsMismatchedPayerBeforeMutation(t *testing.T) {
	application, reservation := newTestPendingApplicationReservation(t)
	store := &applicationEnrollmentStoreStub{application: application, reservation: reservation}
	service := newApplicationEnrollmentServiceForTest(t, store, &applicationEnrollmentIdentityStub{},
		[]string{string(workflowEnrollmentID)}, administrationClockStub{now: application.UpdatedAt.Add(time.Minute)})

	_, _, err := service.ConfirmApplicationPayment(context.Background(), ConfirmApplicationPaymentInput{
		ApplicationID: application.ID, BillingEventID: workflowBillingEventID,
		PayerUserID: workflowOtherUserID, PaidAt: application.UpdatedAt.Add(time.Minute),
	})
	if !errors.Is(err, ErrApplicationEnrollmentConflict) || store.confirmPaymentCalls != 0 {
		t.Fatalf("mismatched-payer confirmation error/calls = %v/%d", err, store.confirmPaymentCalls)
	}
}

func TestActivateEnrollmentFromPaymentIsNonAdminAndIdempotent(t *testing.T) {
	application, reservation := newTestPendingApplicationReservation(t)
	paidAt := application.UpdatedAt.Add(time.Minute)
	requireNoError(t, reservation.Confirm(workflowBillingEventID, paidAt))
	requireNoError(t, application.ConfirmSeat(paidAt))
	enrollment, err := NewEnrollment(workflowEnrollmentID, application, paidAt)
	if err != nil {
		t.Fatalf("NewEnrollment() error = %v", err)
	}
	store := &applicationEnrollmentStoreStub{
		application: application, reservation: reservation, enrollment: enrollment,
	}
	activatedAt := paidAt.Add(time.Minute)
	service := newApplicationEnrollmentServiceForTest(t, store, &applicationEnrollmentIdentityStub{}, nil,
		administrationClockStub{now: activatedAt})
	input := ActivateEnrollmentFromPaymentInput{
		ApplicationID: application.ID, BillingEventID: workflowBillingEventID,
		PayerUserID: application.ApplicantUserID,
	}

	activated, err := service.ActivateEnrollmentFromPayment(context.Background(), input)
	if err != nil || !activated.CanAccess() || activated.ActivatedAt == nil ||
		!activated.ActivatedAt.Equal(activatedAt) || store.activatePaymentCalls != 1 {
		t.Fatalf("ActivateEnrollmentFromPayment() = %+v, %v", activated, err)
	}
	replayed, err := service.ActivateEnrollmentFromPayment(context.Background(), input)
	if err != nil || replayed.ID != activated.ID || store.activatePaymentCalls != 1 {
		t.Fatalf("replayed ActivateEnrollmentFromPayment() = %+v, %v", replayed, err)
	}

	input.BillingEventID = "52000000-0000-4000-8000-000000000099"
	if _, err = service.ActivateEnrollmentFromPayment(context.Background(), input); !errors.Is(err, ErrApplicationEnrollmentConflict) {
		t.Fatalf("different-event activation error = %v", err)
	}
}

func TestExpiredReservationCanBeRenewedWithoutCreatingAnotherApplication(t *testing.T) {
	application, reservation := newTestPendingApplicationReservation(t)
	expiredAt := reservation.ExpiresAt.Add(time.Second)
	requireNoError(t, application.Expire(expiredAt))
	requireNoError(t, reservation.Expire(expiredAt))
	now := expiredAt.Add(time.Minute)
	store := &applicationEnrollmentStoreStub{application: application, reservation: reservation}
	service := newApplicationEnrollmentServiceForTest(t, store, &applicationEnrollmentIdentityStub{},
		[]string{string(workflowRenewedReservationID)}, administrationClockStub{now: now})

	renewed, newReservation, err := service.RenewApplication(context.Background(), ApplicationMutationInput{
		ActorID: application.ApplicantUserID, ApplicationID: application.ID,
	})
	if err != nil {
		t.Fatalf("RenewApplication() error = %v", err)
	}
	if renewed.ID != application.ID || renewed.Status != ApplicationStatusPaymentPending ||
		newReservation.ID != workflowRenewedReservationID || newReservation.Status != SeatReservationStatusHeld ||
		store.renewApplicationCalls != 1 {
		t.Fatalf("RenewApplication() = %+v, %+v", renewed, newReservation)
	}
}

func TestExpireApplicationMakesTimedOutCheckoutVisible(t *testing.T) {
	application, reservation := newTestPendingApplicationReservation(t)
	now := reservation.ExpiresAt.Add(time.Second)
	store := &applicationEnrollmentStoreStub{application: application, reservation: reservation}
	service := newApplicationEnrollmentServiceForTest(t, store, &applicationEnrollmentIdentityStub{}, nil,
		administrationClockStub{now: now})

	expired, expiredReservation, err := service.ExpireApplication(context.Background(), ExpireApplicationInput{ApplicationID: application.ID})
	if err != nil || expired.Status != ApplicationStatusExpired || expired.ExpiredAt == nil ||
		expiredReservation.Status != SeatReservationStatusExpired || expiredReservation.ExpiredAt == nil {
		t.Fatalf("ExpireApplication() = %+v, %+v, %v", expired, expiredReservation, err)
	}
	replayed, replayedReservation, err := service.ExpireApplication(context.Background(), ExpireApplicationInput{ApplicationID: application.ID})
	if err != nil || replayed.ID != expired.ID || replayedReservation.ID != expiredReservation.ID {
		t.Fatalf("ExpireApplication() replay = %+v, %+v, %v", replayed, replayedReservation, err)
	}
}

func TestWithdrawApplicationRequiresOwnerAndReleasesUnexpiredSeat(t *testing.T) {
	application, reservation := newTestPendingApplicationReservation(t)
	store := &applicationEnrollmentStoreStub{application: application, reservation: reservation}
	service := newApplicationEnrollmentServiceForTest(t, store, &applicationEnrollmentIdentityStub{}, nil,
		administrationClockStub{now: application.UpdatedAt.Add(time.Minute)})

	_, err := service.WithdrawApplication(context.Background(), ApplicationMutationInput{
		ActorID: workflowOtherUserID, ApplicationID: application.ID,
	})
	if !errors.Is(err, ErrApplicantOwnershipRequired) || store.withdrawApplicationCalls != 0 {
		t.Fatalf("wrong-owner WithdrawApplication() error = %v", err)
	}

	withdrawn, err := service.WithdrawApplication(context.Background(), ApplicationMutationInput{
		ActorID: application.ApplicantUserID, ApplicationID: application.ID,
	})
	if err != nil || withdrawn.Status != ApplicationStatusWithdrawn ||
		store.reservation.Status != SeatReservationStatusReleased || store.withdrawApplicationCalls != 1 {
		t.Fatalf("WithdrawApplication() = %+v, %v", withdrawn, err)
	}
}

func TestEnrollmentAdministrationCannotBypassFirstPaymentActivation(t *testing.T) {
	pending := newTestEnrollment(t)
	store := &applicationEnrollmentStoreStub{enrollment: pending}
	identity := &applicationEnrollmentIdentityStub{permissions: map[string]bool{
		permissionDecisionKey(workflowAdminID, PermissionEnrollmentAdminister): true,
	}}
	service := newApplicationEnrollmentServiceForTest(t, store, identity, nil,
		administrationClockStub{now: pending.UpdatedAt.Add(time.Minute)})
	_, err := service.ReactivateEnrollment(context.Background(), EnrollmentMutationInput{
		ActorID: workflowAdminID, EnrollmentID: pending.ID,
	})
	if !errors.Is(err, ErrInvalidTransition) || store.updateEnrollmentCalls != 0 {
		t.Fatalf("pending ReactivateEnrollment() error = %v", err)
	}
}

func newApplicationEnrollmentServiceForTest(t *testing.T, store ApplicationEnrollmentStore, identity ApplicationEnrollmentIdentity, ids []string, clock AdministrationClock) *ApplicationEnrollmentService {
	t.Helper()
	service, err := NewApplicationEnrollmentService(store, identity, &academyIDGeneratorStub{ids: ids}, clock)
	if err != nil {
		t.Fatalf("NewApplicationEnrollmentService() error = %v", err)
	}
	return service
}

type applicationEnrollmentIdentityStub struct {
	eligible            map[UserID]bool
	permissions         map[string]bool
	err                 error
	eligibilityRequests int
	permissionRequests  int
}

func (stub *applicationEnrollmentIdentityStub) IsEligibleApplicant(_ context.Context, userID UserID) (bool, error) {
	stub.eligibilityRequests++
	if stub.err != nil {
		return false, stub.err
	}
	return stub.eligible[userID], nil
}
func (stub *applicationEnrollmentIdentityStub) HasPermission(_ context.Context, userID UserID, permission string) (bool, error) {
	stub.permissionRequests++
	if stub.err != nil {
		return false, stub.err
	}
	return stub.permissions[permissionDecisionKey(userID, permission)], nil
}

type applicationEnrollmentStoreStub struct {
	ApplicationEnrollmentStore
	cohort                   Cohort
	course                   Course
	application              Application
	profile                  ApplicationProfile
	reservation              SeatReservation
	enrollment               Enrollment
	createApplicationCalls   int
	submitApplicationCalls   int
	restartApplicationCalls  int
	withdrawApplicationCalls int
	renewApplicationCalls    int
	confirmPaymentCalls      int
	updateEnrollmentCalls    int
	activatePaymentCalls     int
	identityPermissionCalls  int
}

func (stub *applicationEnrollmentStoreStub) FindCohort(context.Context, CohortID) (Cohort, error) {
	return stub.cohort, nil
}
func (stub *applicationEnrollmentStoreStub) FindCourse(context.Context, CourseID) (Course, error) {
	return stub.course, nil
}
func (stub *applicationEnrollmentStoreStub) CreateApplicationDraft(_ context.Context, draft ApplicationDraft, _ time.Time, _ time.Time) (ApplicationDraft, error) {
	stub.createApplicationCalls++
	stub.application, stub.profile = draft.Application, draft.Profile
	return draft, nil
}
func (stub *applicationEnrollmentStoreStub) FindApplicationByApplicantAndCourse(_ context.Context, applicantID UserID, courseID CourseID) (Application, error) {
	if stub.application.ID == "" || stub.application.ApplicantUserID != applicantID || stub.application.CourseID != courseID {
		return Application{}, ErrApplicationNotFound
	}
	return stub.application, nil
}
func (stub *applicationEnrollmentStoreStub) FindApplication(context.Context, ApplicationID) (Application, error) {
	return stub.application, nil
}
func (stub *applicationEnrollmentStoreStub) FindApplicationProfile(context.Context, ApplicationID) (ApplicationProfile, error) {
	return stub.profile, nil
}
func (stub *applicationEnrollmentStoreStub) UpdateApplicationDraft(_ context.Context, application Application, profile ApplicationProfile, _ time.Time, _ time.Time) (ApplicationDraft, error) {
	stub.application, stub.profile = application, profile
	return ApplicationDraft{Application: application, Profile: profile}, nil
}
func (stub *applicationEnrollmentStoreStub) RestartApplicationDraft(_ context.Context, application Application, profile ApplicationProfile, _ time.Time, _ time.Time, _ UserID) (ApplicationDraft, error) {
	stub.restartApplicationCalls++
	stub.application, stub.profile = application, profile
	return ApplicationDraft{Application: application, Profile: profile}, nil
}
func (stub *applicationEnrollmentStoreStub) SubmitApplicationForPayment(_ context.Context, submission ApplicationSubmission, _ time.Time, _ time.Time, _ time.Time) (ApplicationSubmission, error) {
	stub.submitApplicationCalls++
	stub.application, stub.profile, stub.reservation = submission.Application, submission.Profile, submission.Reservation
	return submission, nil
}
func (stub *applicationEnrollmentStoreStub) FindSeatReservationByApplication(context.Context, ApplicationID) (SeatReservation, error) {
	return stub.reservation, nil
}
func (stub *applicationEnrollmentStoreStub) WithdrawApplication(_ context.Context, application Application, reservation SeatReservation, _ time.Time, _ time.Time, _ UserID) (Application, SeatReservation, error) {
	stub.withdrawApplicationCalls++
	stub.application, stub.reservation = application, reservation
	return application, reservation, nil
}
func (stub *applicationEnrollmentStoreStub) ExpireApplication(_ context.Context, application Application, reservation SeatReservation, _ time.Time, _ time.Time) (Application, SeatReservation, error) {
	stub.application, stub.reservation = application, reservation
	return application, reservation, nil
}
func (stub *applicationEnrollmentStoreStub) RenewApplication(_ context.Context, application Application, _ SeatReservation, reservation SeatReservation, _ time.Time, _ UserID) (Application, SeatReservation, error) {
	stub.renewApplicationCalls++
	stub.application, stub.reservation = application, reservation
	return application, reservation, nil
}
func (stub *applicationEnrollmentStoreStub) ConfirmApplicationPayment(_ context.Context, application Application, reservation SeatReservation, enrollment Enrollment, _ time.Time, _ time.Time) (Application, SeatReservation, Enrollment, error) {
	stub.confirmPaymentCalls++
	stub.application, stub.reservation, stub.enrollment = application, reservation, enrollment
	return application, reservation, enrollment, nil
}
func (stub *applicationEnrollmentStoreStub) FindEnrollment(_ context.Context, _ EnrollmentID) (Enrollment, error) {
	return stub.enrollment, nil
}
func (stub *applicationEnrollmentStoreStub) FindEnrollmentByApplication(_ context.Context, _ ApplicationID) (Enrollment, error) {
	return stub.enrollment, nil
}
func (stub *applicationEnrollmentStoreStub) UpdateEnrollment(_ context.Context, enrollment Enrollment, _ time.Time, _ UserID) (Enrollment, error) {
	stub.updateEnrollmentCalls++
	stub.enrollment = enrollment
	return enrollment, nil
}
func (stub *applicationEnrollmentStoreStub) ActivateEnrollmentFromPayment(_ context.Context, enrollment Enrollment, _ time.Time, _ BillingEventID) (Enrollment, error) {
	stub.activatePaymentCalls++
	stub.enrollment = enrollment
	return enrollment, nil
}
func (stub *applicationEnrollmentStoreStub) ListEnrollmentsByUser(_ context.Context, _ UserID, _ int) ([]Enrollment, error) {
	if stub.enrollment.ID == "" {
		return []Enrollment{}, nil
	}
	return []Enrollment{stub.enrollment}, nil
}
func (stub *applicationEnrollmentStoreStub) ListLearnerEnrollments(_ context.Context, _ UserID, _ int) ([]LearnerEnrollment, error) {
	if stub.enrollment.ID == "" {
		return []LearnerEnrollment{}, nil
	}
	return []LearnerEnrollment{{
		Enrollment: stub.enrollment,
		Course:     stub.course,
		Cohort:     stub.cohort,
	}}, nil
}

func TestApplicationEnrollmentService_ListLearnerEnrollments(t *testing.T) {
	cohort := newTestCohort(t)
	course := newPublishedTestCourse(t)
	enrollment := newTestEnrollment(t)

	store := &applicationEnrollmentStoreStub{
		cohort:     cohort,
		course:     course,
		enrollment: enrollment,
	}
	identity := &applicationEnrollmentIdentityStub{}
	service := newApplicationEnrollmentServiceForTest(t, store, identity, nil, administrationClockStub{now: enrollment.UpdatedAt.Add(time.Minute)})

	enrollments, err := service.ListLearnerEnrollments(context.Background(), enrollment.UserID, 10)
	if err != nil {
		t.Fatalf("ListLearnerEnrollments error: %v", err)
	}
	if len(enrollments) != 1 {
		t.Fatalf("expected 1 enrollment, got %d", len(enrollments))
	}
	if enrollments[0].Enrollment.ID != enrollment.ID {
		t.Fatalf("expected enrollment id %s, got %s", enrollment.ID, enrollments[0].Enrollment.ID)
	}
	if enrollments[0].Course.ID != course.ID {
		t.Fatalf("expected course id %s, got %s", course.ID, enrollments[0].Course.ID)
	}
	if enrollments[0].Cohort.ID != cohort.ID {
		t.Fatalf("expected cohort id %s, got %s", cohort.ID, enrollments[0].Cohort.ID)
	}
}
