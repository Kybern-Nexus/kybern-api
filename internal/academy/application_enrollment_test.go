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
		ExperienceLevel: "beginner", HasLaptop: true,
	}
}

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
		!submission.Reservation.ExpiresAt.Equal(submission.Application.CreatedAt.Add(defaultSeatReservationDuration)) ||
		store.createApplicationCalls != 1 || identity.eligibilityRequests != 1 || identity.permissionRequests != 0 {
		t.Fatalf("SubmitApplication() = %+v", submission)
	}

	identity.eligible[testApplicantID] = false
	_, err = service.SubmitApplication(context.Background(), SubmitApplicationInput{
		ApplicantID: testApplicantID, CohortID: cohort.ID, CourseID: course.ID,
		Profile: validApplicationProfileInput(),
	})
	if !errors.Is(err, ErrApplicantNotEligible) || store.createApplicationCalls != 1 {
		t.Fatalf("ineligible SubmitApplication() error = %v", err)
	}
}

func TestConfirmApplicationPaymentCreatesPendingEnrollmentWithoutAdminApprovalAndIsIdempotent(t *testing.T) {
	application, reservation := newTestPendingApplicationReservation(t)
	store := &applicationEnrollmentStoreStub{application: application, reservation: reservation}
	service := newApplicationEnrollmentServiceForTest(t, store, &applicationEnrollmentIdentityStub{},
		[]string{string(workflowEnrollmentID)}, administrationClockStub{now: application.UpdatedAt.Add(time.Minute)})

	confirmed, enrollment, err := service.ConfirmApplicationPayment(context.Background(), ConfirmApplicationPaymentInput{
		ApplicationID: application.ID, BillingEventID: workflowBillingEventID,
	})
	if err != nil {
		t.Fatalf("ConfirmApplicationPayment() error = %v", err)
	}
	if confirmed.Status != ApplicationStatusSeatConfirmed || enrollment.Status != EnrollmentStatusPending ||
		enrollment.CanAccess() || store.confirmPaymentCalls != 1 || store.identityPermissionCalls != 0 {
		t.Fatalf("ConfirmApplicationPayment() = %+v, %+v", confirmed, enrollment)
	}

	replayed, replayedEnrollment, err := service.ConfirmApplicationPayment(context.Background(), ConfirmApplicationPaymentInput{
		ApplicationID: application.ID, BillingEventID: workflowBillingEventID,
	})
	if err != nil || replayed.ID != confirmed.ID || replayedEnrollment.ID != enrollment.ID || store.confirmPaymentCalls != 1 {
		t.Fatalf("idempotent replay = %+v, %+v, %v", replayed, replayedEnrollment, err)
	}

	_, _, err = service.ConfirmApplicationPayment(context.Background(), ConfirmApplicationPaymentInput{
		ApplicationID: application.ID, BillingEventID: "52000000-0000-4000-8000-000000000099",
	})
	if !errors.Is(err, ErrApplicationEnrollmentConflict) {
		t.Fatalf("different billing event error = %v", err)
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
	withdrawApplicationCalls int
	renewApplicationCalls    int
	confirmPaymentCalls      int
	updateEnrollmentCalls    int
	identityPermissionCalls  int
}

func (stub *applicationEnrollmentStoreStub) FindCohort(context.Context, CohortID) (Cohort, error) {
	return stub.cohort, nil
}
func (stub *applicationEnrollmentStoreStub) FindCourse(context.Context, CourseID) (Course, error) {
	return stub.course, nil
}
func (stub *applicationEnrollmentStoreStub) CreateApplication(_ context.Context, submission ApplicationSubmission, _ time.Time, _ time.Time) (ApplicationSubmission, error) {
	stub.createApplicationCalls++
	stub.application, stub.profile, stub.reservation = submission.Application, submission.Profile, submission.Reservation
	return submission, nil
}
func (stub *applicationEnrollmentStoreStub) FindApplication(context.Context, ApplicationID) (Application, error) {
	return stub.application, nil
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
