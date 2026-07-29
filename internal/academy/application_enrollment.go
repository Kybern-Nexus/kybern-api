package academy

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const (
	PermissionApplicationReview    = "academy.application.review"
	PermissionEnrollmentAdminister = "academy.enrollment.administer"
)

var (
	ErrApplicationEnrollmentUnavailable = errors.New("academy application and enrollment workflows are unavailable")
	ErrApplicationEnrollmentForbidden   = errors.New("academy application and enrollment workflow is forbidden")
	ErrApplicantNotEligible             = errors.New("academy applicant is not eligible")
	ErrApplicantOwnershipRequired       = errors.New("academy application belongs to another applicant")
)

// ApplicationEnrollmentIdentity is the narrow Identity boundary required by
// applicant and administrator workflows. Implementations decide active-user
// eligibility and stable permission keys without exposing Identity models.
type ApplicationEnrollmentIdentity interface {
	IsActiveUser(context.Context, UserID) (bool, error)
	HasPermission(context.Context, UserID, string) (bool, error)
}

// ApplicationEnrollmentStore owns Academy persistence and the transaction that
// commits each workflow mutation with its outbox event.
type ApplicationEnrollmentStore interface {
	FindCohort(context.Context, CohortID) (Cohort, error)
	FindCourse(context.Context, CourseID) (Course, error)
	CreateApplication(
		context.Context,
		Application,
		time.Time,
		time.Time,
	) (Application, error)
	FindApplication(context.Context, ApplicationID) (Application, error)
	ListApplicationsByApplicant(context.Context, UserID, int) ([]Application, error)
	ListApplicationsByCourse(context.Context, CourseID, int) ([]Application, error)
	UpdateApplication(
		context.Context,
		Application,
		time.Time,
		UserID,
	) (Application, error)
	AcceptApplication(
		context.Context,
		Application,
		Enrollment,
		time.Time,
		UserID,
	) (Application, Enrollment, error)
	FindEnrollment(context.Context, EnrollmentID) (Enrollment, error)
	FindEnrollmentByApplication(context.Context, ApplicationID) (Enrollment, error)
	ListEnrollmentsByUser(context.Context, UserID, int) ([]Enrollment, error)
	ListEnrollmentsByCourse(context.Context, CourseID, int) ([]Enrollment, error)
	UpdateEnrollment(
		context.Context,
		Enrollment,
		time.Time,
		UserID,
	) (Enrollment, error)
}

type SubmitApplicationInput struct {
	ApplicantID UserID
	CohortID    CohortID
	CourseID    CourseID
}

type ApplicationMutationInput struct {
	ActorID       UserID
	ApplicationID ApplicationID
	Reason        string
}

type EnrollmentMutationInput struct {
	ActorID      UserID
	EnrollmentID EnrollmentID
	Reason       string
}

type ApplicationEnrollmentService struct {
	store    ApplicationEnrollmentStore
	identity ApplicationEnrollmentIdentity
	ids      AcademyIDGenerator
	clock    AdministrationClock
}

func NewApplicationEnrollmentService(
	store ApplicationEnrollmentStore,
	identity ApplicationEnrollmentIdentity,
	ids AcademyIDGenerator,
	clock AdministrationClock,
) (*ApplicationEnrollmentService, error) {
	service := &ApplicationEnrollmentService{
		store: store, identity: identity, ids: ids, clock: clock,
	}
	if err := service.available(); err != nil {
		return nil, err
	}
	return service, nil
}

func (service *ApplicationEnrollmentService) SubmitApplication(
	ctx context.Context,
	input SubmitApplicationInput,
) (Application, error) {
	if err := service.available(); err != nil {
		return Application{}, err
	}
	if err := validateUserID("applicant_user_id", input.ApplicantID); err != nil {
		return Application{}, err
	}
	eligible, err := service.identity.IsActiveUser(ctx, input.ApplicantID)
	if err != nil {
		return Application{}, fmt.Errorf(
			"%w: verify applicant eligibility: %w",
			ErrApplicationEnrollmentUnavailable, err,
		)
	}
	if !eligible {
		return Application{}, ErrApplicantNotEligible
	}
	cohort, err := service.store.FindCohort(ctx, input.CohortID)
	if err != nil {
		return Application{}, service.storeFailure("find cohort", err)
	}
	course, err := service.store.FindCourse(ctx, input.CourseID)
	if err != nil {
		return Application{}, service.storeFailure("find course", err)
	}
	now, err := service.now()
	if err != nil {
		return Application{}, err
	}
	id, err := service.newID("application")
	if err != nil {
		return Application{}, err
	}
	application, err := NewApplication(
		ApplicationID(id), cohort, course, input.ApplicantID, now,
	)
	if err != nil {
		return Application{}, err
	}
	stored, err := service.store.CreateApplication(
		ctx, application, cohort.UpdatedAt, course.UpdatedAt,
	)
	if err != nil {
		return Application{}, service.storeFailure("submit application", err)
	}
	return stored, nil
}

func (service *ApplicationEnrollmentService) WithdrawApplication(
	ctx context.Context,
	input ApplicationMutationInput,
) (Application, error) {
	if err := service.available(); err != nil {
		return Application{}, err
	}
	if err := validateUserID("actor_id", input.ActorID); err != nil {
		return Application{}, err
	}
	application, err := service.store.FindApplication(ctx, input.ApplicationID)
	if err != nil {
		return Application{}, service.storeFailure("find application", err)
	}
	if application.ApplicantUserID != input.ActorID {
		return Application{}, ErrApplicantOwnershipRequired
	}
	now, err := service.now()
	if err != nil {
		return Application{}, err
	}
	previousUpdatedAt := application.UpdatedAt
	if err := application.Withdraw(now); err != nil {
		return Application{}, err
	}
	stored, err := service.store.UpdateApplication(
		ctx, application, previousUpdatedAt, input.ActorID,
	)
	if err != nil {
		return Application{}, service.storeFailure("withdraw application", err)
	}
	return stored, nil
}

func (service *ApplicationEnrollmentService) AcceptApplication(
	ctx context.Context,
	input ApplicationMutationInput,
) (Application, Enrollment, error) {
	if err := service.available(); err != nil {
		return Application{}, Enrollment{}, err
	}
	if err := service.requirePermission(ctx, input.ActorID, PermissionApplicationReview); err != nil {
		return Application{}, Enrollment{}, err
	}
	application, err := service.store.FindApplication(ctx, input.ApplicationID)
	if err != nil {
		return Application{}, Enrollment{}, service.storeFailure("find application", err)
	}
	now, err := service.now()
	if err != nil {
		return Application{}, Enrollment{}, err
	}
	previousUpdatedAt := application.UpdatedAt
	if err := application.Accept(input.ActorID, now); err != nil {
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
	storedApplication, storedEnrollment, err := service.store.AcceptApplication(
		ctx, application, enrollment, previousUpdatedAt, input.ActorID,
	)
	if err != nil {
		return Application{}, Enrollment{}, service.storeFailure("accept application", err)
	}
	return storedApplication, storedEnrollment, nil
}

func (service *ApplicationEnrollmentService) RejectApplication(
	ctx context.Context,
	input ApplicationMutationInput,
) (Application, error) {
	if err := service.available(); err != nil {
		return Application{}, err
	}
	if err := service.requirePermission(ctx, input.ActorID, PermissionApplicationReview); err != nil {
		return Application{}, err
	}
	application, err := service.store.FindApplication(ctx, input.ApplicationID)
	if err != nil {
		return Application{}, service.storeFailure("find application", err)
	}
	now, err := service.now()
	if err != nil {
		return Application{}, err
	}
	previousUpdatedAt := application.UpdatedAt
	if err := application.Reject(input.ActorID, input.Reason, now); err != nil {
		return Application{}, err
	}
	stored, err := service.store.UpdateApplication(
		ctx, application, previousUpdatedAt, input.ActorID,
	)
	if err != nil {
		return Application{}, service.storeFailure("reject application", err)
	}
	return stored, nil
}

func (service *ApplicationEnrollmentService) SuspendEnrollment(
	ctx context.Context,
	input EnrollmentMutationInput,
) (Enrollment, error) {
	return service.changeEnrollment(ctx, input, EnrollmentStatusSuspended)
}

func (service *ApplicationEnrollmentService) ReactivateEnrollment(
	ctx context.Context,
	input EnrollmentMutationInput,
) (Enrollment, error) {
	return service.changeEnrollment(ctx, input, EnrollmentStatusActive)
}

func (service *ApplicationEnrollmentService) CompleteEnrollment(
	ctx context.Context,
	input EnrollmentMutationInput,
) (Enrollment, error) {
	return service.changeEnrollment(ctx, input, EnrollmentStatusCompleted)
}

func (service *ApplicationEnrollmentService) CancelEnrollment(
	ctx context.Context,
	input EnrollmentMutationInput,
) (Enrollment, error) {
	return service.changeEnrollment(ctx, input, EnrollmentStatusCancelled)
}

func (service *ApplicationEnrollmentService) changeEnrollment(
	ctx context.Context,
	input EnrollmentMutationInput,
	next EnrollmentStatus,
) (Enrollment, error) {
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
	stored, err := service.store.UpdateEnrollment(
		ctx, enrollment, previousUpdatedAt, input.ActorID,
	)
	if err != nil {
		return Enrollment{}, service.storeFailure("change enrollment status", err)
	}
	return stored, nil
}

func (service *ApplicationEnrollmentService) available() error {
	if service == nil || service.store == nil || service.identity == nil ||
		service.ids == nil || service.clock == nil {
		return ErrApplicationEnrollmentUnavailable
	}
	return nil
}

func (service *ApplicationEnrollmentService) requirePermission(
	ctx context.Context,
	actorID UserID,
	permission string,
) error {
	if err := validateUserID("actor_id", actorID); err != nil {
		return err
	}
	allowed, err := service.identity.HasPermission(ctx, actorID, permission)
	if err != nil {
		return fmt.Errorf(
			"%w: authorize %s: %w",
			ErrApplicationEnrollmentUnavailable, permission, err,
		)
	}
	if !allowed {
		return fmt.Errorf("%w: missing %s", ErrApplicationEnrollmentForbidden, permission)
	}
	return nil
}

func (service *ApplicationEnrollmentService) now() (time.Time, error) {
	now := service.clock.Now().UTC()
	if now.IsZero() {
		return time.Time{}, fmt.Errorf(
			"%w: clock returned zero time", ErrApplicationEnrollmentUnavailable,
		)
	}
	return now, nil
}

func (service *ApplicationEnrollmentService) newID(label string) (string, error) {
	id, err := service.ids.NewID()
	if err != nil {
		return "", fmt.Errorf("%w: %s: %w", ErrAcademyIDGenerationFailed, label, err)
	}
	if !isCanonicalUUID(id) {
		return "", fmt.Errorf(
			"%w: %s generator returned invalid UUID",
			ErrAcademyIDGenerationFailed, label,
		)
	}
	return id, nil
}

func (service *ApplicationEnrollmentService) storeFailure(operation string, err error) error {
	if errors.Is(err, ErrInvalidModel) || errors.Is(err, ErrInvalidTransition) ||
		errors.Is(err, ErrCohortNotFound) || errors.Is(err, ErrCourseNotFound) ||
		errors.Is(err, ErrApplicationNotFound) || errors.Is(err, ErrEnrollmentNotFound) ||
		errors.Is(err, ErrApplicationAlreadyExists) || errors.Is(err, ErrEnrollmentAlreadyExists) ||
		errors.Is(err, ErrConcurrentApplicationEnrollmentUpdate) ||
		errors.Is(err, ErrCohortCapacityReached) ||
		errors.Is(err, ErrApplicationEnrollmentConflict) {
		return err
	}
	return fmt.Errorf("%w: %s: %w", ErrApplicationEnrollmentUnavailable, operation, err)
}
