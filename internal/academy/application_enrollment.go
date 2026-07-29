package academy

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const (
	PermissionEnrollmentAdminister = "academy.enrollment.administer"
	defaultSeatReservationDuration = 30 * time.Minute
)

var (
	ErrApplicationEnrollmentUnavailable = errors.New("academy application and enrollment workflows are unavailable")
	ErrApplicationEnrollmentForbidden   = errors.New("academy application and enrollment workflow is forbidden")
	ErrApplicantNotEligible             = errors.New("academy applicant is not eligible")
	ErrApplicantOwnershipRequired       = errors.New("academy application belongs to another applicant")
	ErrSeatReservationExpired           = errors.New("academy seat reservation has expired")
)

// ApplicationEnrollmentIdentity accepts both pending and active Identity
// users. Suspended, deactivated, and unknown users are not eligible to apply.
type ApplicationEnrollmentIdentity interface {
	IsEligibleApplicant(context.Context, UserID) (bool, error)
	HasPermission(context.Context, UserID, string) (bool, error)
}

type ApplicationSubmission struct {
	Application Application
	Profile     ApplicationProfile
	Reservation SeatReservation
}

type ApplicationEnrollmentStore interface {
	FindCohort(context.Context, CohortID) (Cohort, error)
	FindCourse(context.Context, CourseID) (Course, error)
	CreateApplication(
		context.Context, ApplicationSubmission, time.Time, time.Time,
	) (ApplicationSubmission, error)
	FindApplication(context.Context, ApplicationID) (Application, error)
	FindSeatReservationByApplication(context.Context, ApplicationID) (SeatReservation, error)
	ListApplicationsByApplicant(context.Context, UserID, int) ([]Application, error)
	ListApplicationsByCourse(context.Context, CourseID, int) ([]Application, error)
	WithdrawApplication(
		context.Context, Application, SeatReservation, time.Time, time.Time, UserID,
	) (Application, SeatReservation, error)
	ExpireApplication(
		context.Context, Application, SeatReservation, time.Time, time.Time,
	) (Application, SeatReservation, error)
	RenewApplication(
		context.Context, Application, SeatReservation, SeatReservation, time.Time, UserID,
	) (Application, SeatReservation, error)
	ConfirmApplicationPayment(
		context.Context, Application, SeatReservation, Enrollment, time.Time, time.Time,
	) (Application, SeatReservation, Enrollment, error)
	FindEnrollment(context.Context, EnrollmentID) (Enrollment, error)
	FindEnrollmentByApplication(context.Context, ApplicationID) (Enrollment, error)
	ListEnrollmentsByUser(context.Context, UserID, int) ([]Enrollment, error)
	ListEnrollmentsByCourse(context.Context, CourseID, int) ([]Enrollment, error)
	UpdateEnrollment(context.Context, Enrollment, time.Time, UserID) (Enrollment, error)
}

type SubmitApplicationInput struct {
	ApplicantID UserID
	CohortID    CohortID
	CourseID    CourseID
	Profile     ApplicationProfileInput
}

type ApplicationMutationInput struct {
	ActorID       UserID
	ApplicationID ApplicationID
}

type ConfirmApplicationPaymentInput struct {
	ApplicationID  ApplicationID
	BillingEventID BillingEventID
}

type ExpireApplicationInput struct {
	ApplicationID ApplicationID
}

type EnrollmentMutationInput struct {
	ActorID      UserID
	EnrollmentID EnrollmentID
	Reason       string
}

type ApplicationEnrollmentService struct {
	store               ApplicationEnrollmentStore
	identity            ApplicationEnrollmentIdentity
	ids                 AcademyIDGenerator
	clock               AdministrationClock
	reservationDuration time.Duration
}

func NewApplicationEnrollmentService(
	store ApplicationEnrollmentStore,
	identity ApplicationEnrollmentIdentity,
	ids AcademyIDGenerator,
	clock AdministrationClock,
) (*ApplicationEnrollmentService, error) {
	service := &ApplicationEnrollmentService{
		store: store, identity: identity, ids: ids, clock: clock,
		reservationDuration: defaultSeatReservationDuration,
	}
	if err := service.available(); err != nil {
		return nil, err
	}
	return service, nil
}

func (service *ApplicationEnrollmentService) SubmitApplication(
	ctx context.Context,
	input SubmitApplicationInput,
) (ApplicationSubmission, error) {
	if err := service.available(); err != nil {
		return ApplicationSubmission{}, err
	}
	if err := validateUserID("applicant_user_id", input.ApplicantID); err != nil {
		return ApplicationSubmission{}, err
	}
	eligible, err := service.identity.IsEligibleApplicant(ctx, input.ApplicantID)
	if err != nil {
		return ApplicationSubmission{}, fmt.Errorf("%w: verify applicant eligibility: %w", ErrApplicationEnrollmentUnavailable, err)
	}
	if !eligible {
		return ApplicationSubmission{}, ErrApplicantNotEligible
	}
	cohort, err := service.store.FindCohort(ctx, input.CohortID)
	if err != nil {
		return ApplicationSubmission{}, service.storeFailure("find cohort", err)
	}
	course, err := service.store.FindCourse(ctx, input.CourseID)
	if err != nil {
		return ApplicationSubmission{}, service.storeFailure("find course", err)
	}
	now, err := service.now()
	if err != nil {
		return ApplicationSubmission{}, err
	}
	applicationID, err := service.newID("application")
	if err != nil {
		return ApplicationSubmission{}, err
	}
	profileID, err := service.newID("application profile")
	if err != nil {
		return ApplicationSubmission{}, err
	}
	reservationID, err := service.newID("seat reservation")
	if err != nil {
		return ApplicationSubmission{}, err
	}
	application, err := NewApplication(ApplicationID(applicationID), cohort, course, input.ApplicantID, now)
	if err != nil {
		return ApplicationSubmission{}, err
	}
	profile, err := NewApplicationProfile(ApplicationProfileID(profileID), application, input.Profile, now)
	if err != nil {
		return ApplicationSubmission{}, err
	}
	reservation, err := NewSeatReservation(
		SeatReservationID(reservationID), application, now, now.Add(service.reservationDuration),
	)
	if err != nil {
		return ApplicationSubmission{}, err
	}
	stored, err := service.store.CreateApplication(
		ctx, ApplicationSubmission{Application: application, Profile: profile, Reservation: reservation},
		cohort.UpdatedAt, course.UpdatedAt,
	)
	if err != nil {
		return ApplicationSubmission{}, service.storeFailure("submit application", err)
	}
	return stored, nil
}

func (service *ApplicationEnrollmentService) RenewApplication(
	ctx context.Context,
	input ApplicationMutationInput,
) (Application, SeatReservation, error) {
	if err := service.available(); err != nil {
		return Application{}, SeatReservation{}, err
	}
	if err := validateUserID("actor_id", input.ActorID); err != nil {
		return Application{}, SeatReservation{}, err
	}
	application, err := service.store.FindApplication(ctx, input.ApplicationID)
	if err != nil {
		return Application{}, SeatReservation{}, service.storeFailure("find application", err)
	}
	if application.ApplicantUserID != input.ActorID {
		return Application{}, SeatReservation{}, ErrApplicantOwnershipRequired
	}
	if application.Status != ApplicationStatusExpired {
		return Application{}, SeatReservation{}, ErrApplicationEnrollmentConflict
	}
	reservation, err := service.store.FindSeatReservationByApplication(ctx, application.ID)
	if err != nil {
		return Application{}, SeatReservation{}, service.storeFailure("find seat reservation", err)
	}
	if reservation.Status != SeatReservationStatusExpired {
		return Application{}, SeatReservation{}, ErrApplicationEnrollmentConflict
	}
	now, err := service.now()
	if err != nil {
		return Application{}, SeatReservation{}, err
	}
	applicationUpdatedAt := application.UpdatedAt
	if err := application.Renew(now); err != nil {
		return Application{}, SeatReservation{}, err
	}
	id, err := service.newID("seat reservation")
	if err != nil {
		return Application{}, SeatReservation{}, err
	}
	newReservation, err := NewSeatReservation(
		SeatReservationID(id), application, now, now.Add(service.reservationDuration),
	)
	if err != nil {
		return Application{}, SeatReservation{}, err
	}
	storedApplication, storedReservation, err := service.store.RenewApplication(
		ctx, application, reservation, newReservation, applicationUpdatedAt, input.ActorID,
	)
	if err != nil {
		return Application{}, SeatReservation{}, service.storeFailure("renew application", err)
	}
	return storedApplication, storedReservation, nil
}

// ExpireApplication atomically makes a timed-out payment window visible and
// releases its capacity. A scheduler may call it proactively; retry flows may
// call it before RenewApplication.
func (service *ApplicationEnrollmentService) ExpireApplication(
	ctx context.Context,
	input ExpireApplicationInput,
) (Application, SeatReservation, error) {
	if err := service.available(); err != nil {
		return Application{}, SeatReservation{}, err
	}
	application, err := service.store.FindApplication(ctx, input.ApplicationID)
	if err != nil {
		return Application{}, SeatReservation{}, service.storeFailure("find application", err)
	}
	reservation, err := service.store.FindSeatReservationByApplication(ctx, application.ID)
	if err != nil {
		return Application{}, SeatReservation{}, service.storeFailure("find seat reservation", err)
	}
	if application.Status == ApplicationStatusExpired && reservation.Status == SeatReservationStatusExpired {
		return application, reservation, nil
	}
	if application.Status != ApplicationStatusPaymentPending || reservation.Status != SeatReservationStatusHeld {
		return Application{}, SeatReservation{}, ErrApplicationEnrollmentConflict
	}
	now, err := service.now()
	if err != nil {
		return Application{}, SeatReservation{}, err
	}
	if now.Before(reservation.ExpiresAt) {
		return Application{}, SeatReservation{}, ErrApplicationEnrollmentConflict
	}
	applicationUpdatedAt, reservationUpdatedAt := application.UpdatedAt, reservation.UpdatedAt
	if err := application.Expire(now); err != nil {
		return Application{}, SeatReservation{}, err
	}
	if err := reservation.Expire(now); err != nil {
		return Application{}, SeatReservation{}, err
	}
	storedApplication, storedReservation, err := service.store.ExpireApplication(
		ctx, application, reservation, applicationUpdatedAt, reservationUpdatedAt,
	)
	if err != nil {
		return Application{}, SeatReservation{}, service.storeFailure("expire application", err)
	}
	return storedApplication, storedReservation, nil
}

func (service *ApplicationEnrollmentService) WithdrawApplication(
	ctx context.Context,
	input ApplicationMutationInput,
) (Application, error) {
	application, reservation, now, err := service.ownedPendingApplication(ctx, input)
	if err != nil {
		return Application{}, err
	}
	if !now.Before(reservation.ExpiresAt) {
		return Application{}, ErrSeatReservationExpired
	}
	applicationUpdatedAt := application.UpdatedAt
	reservationUpdatedAt := reservation.UpdatedAt
	if err := application.Withdraw(now); err != nil {
		return Application{}, err
	}
	if err := reservation.Release(now); err != nil {
		return Application{}, err
	}
	stored, _, err := service.store.WithdrawApplication(
		ctx, application, reservation, applicationUpdatedAt, reservationUpdatedAt, input.ActorID,
	)
	if err != nil {
		return Application{}, service.storeFailure("withdraw application", err)
	}
	return stored, nil
}

// ConfirmApplicationPayment is the dedicated Billing-to-Academy boundary. It
// must be called only after Billing has verified a payment that satisfies the
// configured seat-confirmation policy. It does not accept an administrator ID.
func (service *ApplicationEnrollmentService) ConfirmApplicationPayment(
	ctx context.Context,
	input ConfirmApplicationPaymentInput,
) (Application, Enrollment, error) {
	if err := service.available(); err != nil {
		return Application{}, Enrollment{}, err
	}
	if err := validateApplicationID(input.ApplicationID); err != nil {
		return Application{}, Enrollment{}, err
	}
	if err := validateBillingEventID(input.BillingEventID); err != nil {
		return Application{}, Enrollment{}, err
	}
	application, err := service.store.FindApplication(ctx, input.ApplicationID)
	if err != nil {
		return Application{}, Enrollment{}, service.storeFailure("find application", err)
	}
	reservation, err := service.store.FindSeatReservationByApplication(ctx, input.ApplicationID)
	if err != nil {
		return Application{}, Enrollment{}, service.storeFailure("find seat reservation", err)
	}
	if application.Status == ApplicationStatusSeatConfirmed && reservation.Status == SeatReservationStatusConfirmed {
		if reservation.BillingEventID == nil || *reservation.BillingEventID != input.BillingEventID {
			return Application{}, Enrollment{}, ErrApplicationEnrollmentConflict
		}
		enrollment, findErr := service.store.FindEnrollmentByApplication(ctx, application.ID)
		if findErr != nil {
			return Application{}, Enrollment{}, service.storeFailure("find confirmed enrollment", findErr)
		}
		return application, enrollment, nil
	}
	if application.Status != ApplicationStatusPaymentPending || reservation.Status != SeatReservationStatusHeld {
		return Application{}, Enrollment{}, ErrApplicationEnrollmentConflict
	}
	now, err := service.now()
	if err != nil {
		return Application{}, Enrollment{}, err
	}
	if !now.Before(reservation.ExpiresAt) {
		return Application{}, Enrollment{}, ErrSeatReservationExpired
	}
	applicationUpdatedAt := application.UpdatedAt
	reservationUpdatedAt := reservation.UpdatedAt
	if err := reservation.Confirm(input.BillingEventID, now); err != nil {
		return Application{}, Enrollment{}, err
	}
	if err := application.ConfirmSeat(now); err != nil {
		return Application{}, Enrollment{}, err
	}
	id, err := service.newID("enrollment")
	if err != nil {
		return Application{}, Enrollment{}, err
	}
	enrollment, err := NewEnrollment(EnrollmentID(id), application, now)
	if err != nil {
		return Application{}, Enrollment{}, err
	}
	storedApplication, _, storedEnrollment, err := service.store.ConfirmApplicationPayment(
		ctx, application, reservation, enrollment, applicationUpdatedAt, reservationUpdatedAt,
	)
	if err != nil {
		return Application{}, Enrollment{}, service.storeFailure("confirm application payment", err)
	}
	return storedApplication, storedEnrollment, nil
}

func (service *ApplicationEnrollmentService) ownedPendingApplication(
	ctx context.Context,
	input ApplicationMutationInput,
) (Application, SeatReservation, time.Time, error) {
	if err := service.available(); err != nil {
		return Application{}, SeatReservation{}, time.Time{}, err
	}
	if err := validateUserID("actor_id", input.ActorID); err != nil {
		return Application{}, SeatReservation{}, time.Time{}, err
	}
	application, err := service.store.FindApplication(ctx, input.ApplicationID)
	if err != nil {
		return Application{}, SeatReservation{}, time.Time{}, service.storeFailure("find application", err)
	}
	if application.ApplicantUserID != input.ActorID {
		return Application{}, SeatReservation{}, time.Time{}, ErrApplicantOwnershipRequired
	}
	if application.Status != ApplicationStatusPaymentPending {
		return Application{}, SeatReservation{}, time.Time{}, ErrApplicationEnrollmentConflict
	}
	reservation, err := service.store.FindSeatReservationByApplication(ctx, application.ID)
	if err != nil {
		return Application{}, SeatReservation{}, time.Time{}, service.storeFailure("find seat reservation", err)
	}
	if reservation.Status != SeatReservationStatusHeld {
		return Application{}, SeatReservation{}, time.Time{}, ErrApplicationEnrollmentConflict
	}
	now, err := service.now()
	return application, reservation, now, err
}

func (service *ApplicationEnrollmentService) SuspendEnrollment(ctx context.Context, input EnrollmentMutationInput) (Enrollment, error) {
	return service.changeEnrollment(ctx, input, EnrollmentStatusSuspended)
}
func (service *ApplicationEnrollmentService) ReactivateEnrollment(ctx context.Context, input EnrollmentMutationInput) (Enrollment, error) {
	return service.changeEnrollment(ctx, input, EnrollmentStatusActive)
}
func (service *ApplicationEnrollmentService) CompleteEnrollment(ctx context.Context, input EnrollmentMutationInput) (Enrollment, error) {
	return service.changeEnrollment(ctx, input, EnrollmentStatusCompleted)
}
func (service *ApplicationEnrollmentService) CancelEnrollment(ctx context.Context, input EnrollmentMutationInput) (Enrollment, error) {
	return service.changeEnrollment(ctx, input, EnrollmentStatusCancelled)
}

func (service *ApplicationEnrollmentService) changeEnrollment(ctx context.Context, input EnrollmentMutationInput, next EnrollmentStatus) (Enrollment, error) {
	if err := service.available(); err != nil {
		return Enrollment{}, err
	}
	if err := service.requirePermission(ctx, input.ActorID, PermissionEnrollmentAdminister); err != nil {
		return Enrollment{}, err
	}
	enrollment, err := service.store.FindEnrollment(ctx, input.EnrollmentID)
	if err != nil {
		return Enrollment{}, service.storeFailure("find enrollment", err)
	}
	now, err := service.now()
	if err != nil {
		return Enrollment{}, err
	}
	previousUpdatedAt := enrollment.UpdatedAt
	switch next {
	case EnrollmentStatusSuspended:
		err = enrollment.Suspend(input.Reason, now)
	case EnrollmentStatusActive:
		if enrollment.Status != EnrollmentStatusSuspended {
			err = invalidTransition("enrollment", enrollment.Status, next)
		} else {
			err = enrollment.Reactivate(now)
		}
	case EnrollmentStatusCompleted:
		err = enrollment.Complete(now)
	case EnrollmentStatusCancelled:
		err = enrollment.Cancel(input.Reason, now)
	default:
		err = invalidField("enrollment_status", "is unsupported")
	}
	if err != nil {
		return Enrollment{}, err
	}
	stored, err := service.store.UpdateEnrollment(ctx, enrollment, previousUpdatedAt, input.ActorID)
	if err != nil {
		return Enrollment{}, service.storeFailure("change enrollment status", err)
	}
	return stored, nil
}

func (service *ApplicationEnrollmentService) available() error {
	if service == nil || service.store == nil || service.identity == nil || service.ids == nil || service.clock == nil || service.reservationDuration <= 0 {
		return ErrApplicationEnrollmentUnavailable
	}
	return nil
}

func (service *ApplicationEnrollmentService) requirePermission(ctx context.Context, actorID UserID, permission string) error {
	if err := validateUserID("actor_id", actorID); err != nil {
		return err
	}
	allowed, err := service.identity.HasPermission(ctx, actorID, permission)
	if err != nil {
		return fmt.Errorf("%w: authorize %s: %w", ErrApplicationEnrollmentUnavailable, permission, err)
	}
	if !allowed {
		return fmt.Errorf("%w: missing %s", ErrApplicationEnrollmentForbidden, permission)
	}
	return nil
}

func (service *ApplicationEnrollmentService) now() (time.Time, error) {
	now := service.clock.Now().UTC()
	if now.IsZero() {
		return time.Time{}, fmt.Errorf("%w: clock returned zero time", ErrApplicationEnrollmentUnavailable)
	}
	return now, nil
}

func (service *ApplicationEnrollmentService) newID(label string) (string, error) {
	id, err := service.ids.NewID()
	if err != nil {
		return "", fmt.Errorf("%w: %s: %w", ErrAcademyIDGenerationFailed, label, err)
	}
	if !isCanonicalUUID(id) {
		return "", fmt.Errorf("%w: %s generator returned invalid UUID", ErrAcademyIDGenerationFailed, label)
	}
	return id, nil
}

func (service *ApplicationEnrollmentService) storeFailure(operation string, err error) error {
	if errors.Is(err, ErrInvalidModel) || errors.Is(err, ErrInvalidTransition) ||
		errors.Is(err, ErrCohortNotFound) || errors.Is(err, ErrCourseNotFound) ||
		errors.Is(err, ErrApplicationNotFound) || errors.Is(err, ErrSeatReservationNotFound) ||
		errors.Is(err, ErrEnrollmentNotFound) || errors.Is(err, ErrApplicationAlreadyExists) ||
		errors.Is(err, ErrEnrollmentAlreadyExists) || errors.Is(err, ErrConcurrentApplicationEnrollmentUpdate) ||
		errors.Is(err, ErrCohortCapacityReached) || errors.Is(err, ErrApplicationEnrollmentConflict) {
		return err
	}
	return fmt.Errorf("%w: %s: %w", ErrApplicationEnrollmentUnavailable, operation, err)
}
