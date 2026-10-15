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

type ApplicationDraft struct {
	Application Application
	Profile     ApplicationProfile
}

type ApplicationNextAction string

const (
	ApplicationNextActionCompleteForm       ApplicationNextAction = "complete_application"
	ApplicationNextActionContinueToPayment  ApplicationNextAction = "continue_to_payment"
	ApplicationNextActionRestartApplication ApplicationNextAction = "restart_application"
	ApplicationNextActionPaymentRequired    ApplicationNextAction = "payment_required"
	ApplicationNextActionRenewPayment       ApplicationNextAction = "renew_payment_window"
	ApplicationNextActionAccessProvisioning ApplicationNextAction = "access_provisioning"
	ApplicationNextActionEnrolled           ApplicationNextAction = "enrolled"
	ApplicationNextActionWithdrawn          ApplicationNextAction = "withdrawn"
)

// ApplicationProgress is the Academy-owned resume view. Billing attaches or
// reuses the actual checkout session when NextAction is payment_required.
type ApplicationProgress struct {
	Application   Application
	Profile       ApplicationProfile
	Reservation   *SeatReservation
	Enrollment    *Enrollment
	MissingFields []string
	NextAction    ApplicationNextAction
}

type ApplicationEnrollmentStore interface {
	FindCohort(context.Context, CohortID) (Cohort, error)
	FindCourse(context.Context, CourseID) (Course, error)
	CreateApplicationDraft(context.Context, ApplicationDraft, time.Time, time.Time) (ApplicationDraft, error)
	FindApplicationByApplicantAndCourse(context.Context, UserID, CourseID) (Application, error)
	FindApplication(context.Context, ApplicationID) (Application, error)
	FindApplicationProfile(context.Context, ApplicationID) (ApplicationProfile, error)
	UpdateApplicationDraft(context.Context, Application, ApplicationProfile, time.Time, time.Time) (ApplicationDraft, error)
	RestartApplicationDraft(context.Context, Application, ApplicationProfile, time.Time, time.Time, UserID) (ApplicationDraft, error)
	SubmitApplicationForPayment(context.Context, ApplicationSubmission, time.Time, time.Time, time.Time) (ApplicationSubmission, error)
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
	ListLearnerEnrollments(context.Context, UserID, int) ([]LearnerEnrollment, error)
	ListEnrollmentsByCourse(context.Context, CourseID, int) ([]Enrollment, error)
	UpdateEnrollment(context.Context, Enrollment, time.Time, UserID) (Enrollment, error)
	ActivateEnrollmentFromPayment(context.Context, Enrollment, time.Time, BillingEventID) (Enrollment, error)
}

type SubmitApplicationInput struct {
	ApplicantID UserID
	CohortID    CohortID
	CourseID    CourseID
	Profile     ApplicationProfileInput
}

type StartOrResumeApplicationInput struct {
	ApplicantID UserID
	CohortID    CohortID
	CourseID    CourseID
}

type SaveApplicationDraftInput struct {
	ActorID       UserID
	ApplicationID ApplicationID
	Profile       ApplicationProfileInput
}

type ApplicationMutationInput struct {
	ActorID       UserID
	ApplicationID ApplicationID
	PaymentPlan   PaymentPlan
}

type ConfirmApplicationPaymentInput struct {
	ApplicationID  ApplicationID
	BillingEventID BillingEventID
	PayerUserID    UserID
	PaidAt         time.Time
}

type ActivateEnrollmentFromPaymentInput struct {
	ApplicationID  ApplicationID
	BillingEventID BillingEventID
	PayerUserID    UserID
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
	progress, err := service.StartOrResumeApplication(ctx, StartOrResumeApplicationInput{
		ApplicantID: input.ApplicantID, CohortID: input.CohortID, CourseID: input.CourseID,
	})
	if err != nil {
		return ApplicationSubmission{}, err
	}
	for range 5 {
		if progress.Application.Status != ApplicationStatusDraft {
			if progress.Reservation == nil {
				return ApplicationSubmission{}, ErrApplicationEnrollmentConflict
			}
			return ApplicationSubmission{
				Application: progress.Application, Profile: progress.Profile, Reservation: *progress.Reservation,
			}, nil
		}
		if !applicationProfileMatchesInput(progress.Profile, input.Profile) {
			progress, err = service.SaveApplicationDraft(ctx, SaveApplicationDraftInput{
				ActorID: input.ApplicantID, ApplicationID: progress.Application.ID, Profile: input.Profile,
			})
			if errors.Is(err, ErrConcurrentApplicationEnrollmentUpdate) {
				progress, err = service.GetApplicationProgress(ctx, input.ApplicantID, input.CourseID)
				if err != nil {
					return ApplicationSubmission{}, err
				}
				continue
			}
			if err != nil {
				return ApplicationSubmission{}, err
			}
		}
		submission, submitErr := service.SubmitApplicationForPayment(ctx, ApplicationMutationInput{
			ActorID: input.ApplicantID, ApplicationID: progress.Application.ID,
		})
		if !errors.Is(submitErr, ErrConcurrentApplicationEnrollmentUpdate) {
			return submission, submitErr
		}
		progress, err = service.GetApplicationProgress(ctx, input.ApplicantID, input.CourseID)
		if err != nil {
			return ApplicationSubmission{}, err
		}
	}
	return ApplicationSubmission{}, ErrConcurrentApplicationEnrollmentUpdate
}

func applicationProfileMatchesInput(profile ApplicationProfile, input ApplicationProfileInput) bool {
	if profile.FirstName != input.FirstName || profile.LastName != input.LastName ||
		profile.Phone != input.Phone || profile.CurrentRole != input.CurrentRole ||
		profile.LearningGoal != input.LearningGoal || profile.ExperienceLevel != input.ExperienceLevel {
		return false
	}
	if profile.HasLaptop == nil || input.HasLaptop == nil {
		return profile.HasLaptop == nil && input.HasLaptop == nil
	}
	return *profile.HasLaptop == *input.HasLaptop
}

func (service *ApplicationEnrollmentService) StartOrResumeApplication(
	ctx context.Context,
	input StartOrResumeApplicationInput,
) (ApplicationProgress, error) {
	if err := service.available(); err != nil {
		return ApplicationProgress{}, err
	}
	if err := validateUserID("applicant_user_id", input.ApplicantID); err != nil {
		return ApplicationProgress{}, err
	}
	if err := validateCohortID(input.CohortID); err != nil {
		return ApplicationProgress{}, err
	}
	if err := validateCourseID(input.CourseID); err != nil {
		return ApplicationProgress{}, err
	}
	existing, err := service.store.FindApplicationByApplicantAndCourse(ctx, input.ApplicantID, input.CourseID)
	if err == nil {
		if existing.CohortID != input.CohortID {
			return ApplicationProgress{}, ErrApplicationEnrollmentConflict
		}
		return service.loadApplicationProgress(ctx, existing, input.ApplicantID)
	}
	if !errors.Is(err, ErrApplicationNotFound) {
		return ApplicationProgress{}, service.storeFailure("find resumable application", err)
	}
	eligible, err := service.identity.IsEligibleApplicant(ctx, input.ApplicantID)
	if err != nil {
		return ApplicationProgress{}, fmt.Errorf("%w: verify applicant eligibility: %w", ErrApplicationEnrollmentUnavailable, err)
	}
	if !eligible {
		return ApplicationProgress{}, ErrApplicantNotEligible
	}
	cohort, err := service.store.FindCohort(ctx, input.CohortID)
	if err != nil {
		return ApplicationProgress{}, service.storeFailure("find cohort", err)
	}
	course, err := service.store.FindCourse(ctx, input.CourseID)
	if err != nil {
		return ApplicationProgress{}, service.storeFailure("find course", err)
	}
	now, err := service.now()
	if err != nil {
		return ApplicationProgress{}, err
	}
	applicationID, err := service.newID("application")
	if err != nil {
		return ApplicationProgress{}, err
	}
	profileID, err := service.newID("application profile")
	if err != nil {
		return ApplicationProgress{}, err
	}
	application, err := NewApplicationDraft(ApplicationID(applicationID), cohort, course, input.ApplicantID, now)
	if err != nil {
		return ApplicationProgress{}, err
	}
	profile, err := NewApplicationProfile(ApplicationProfileID(profileID), application, ApplicationProfileInput{}, now)
	if err != nil {
		return ApplicationProgress{}, err
	}
	stored, err := service.store.CreateApplicationDraft(
		ctx, ApplicationDraft{Application: application, Profile: profile},
		cohort.UpdatedAt, course.UpdatedAt,
	)
	if errors.Is(err, ErrApplicationAlreadyExists) {
		existing, findErr := service.store.FindApplicationByApplicantAndCourse(ctx, input.ApplicantID, input.CourseID)
		if findErr != nil {
			return ApplicationProgress{}, service.storeFailure("find concurrently started application", findErr)
		}
		return service.loadApplicationProgress(ctx, existing, input.ApplicantID)
	}
	if err != nil {
		return ApplicationProgress{}, service.storeFailure("start application", err)
	}
	return service.progressFromDraft(stored), nil
}

func (service *ApplicationEnrollmentService) SaveApplicationDraft(
	ctx context.Context,
	input SaveApplicationDraftInput,
) (ApplicationProgress, error) {
	if err := service.available(); err != nil {
		return ApplicationProgress{}, err
	}
	if err := validateUserID("actor_id", input.ActorID); err != nil {
		return ApplicationProgress{}, err
	}
	application, err := service.store.FindApplication(ctx, input.ApplicationID)
	if err != nil {
		return ApplicationProgress{}, service.storeFailure("find application draft", err)
	}
	if application.ApplicantUserID != input.ActorID {
		return ApplicationProgress{}, ErrApplicantOwnershipRequired
	}
	if application.Status != ApplicationStatusDraft {
		return ApplicationProgress{}, ErrApplicationEnrollmentConflict
	}
	profile, err := service.store.FindApplicationProfile(ctx, application.ID)
	if err != nil {
		return ApplicationProgress{}, service.storeFailure("find application profile", err)
	}
	now, err := service.mutationTime(application.UpdatedAt, profile.UpdatedAt)
	if err != nil {
		return ApplicationProgress{}, err
	}
	applicationUpdatedAt, profileUpdatedAt := application.UpdatedAt, profile.UpdatedAt
	if err := profile.Replace(input.Profile, now); err != nil {
		return ApplicationProgress{}, err
	}
	application.UpdatedAt = now
	if err := application.Validate(); err != nil {
		return ApplicationProgress{}, err
	}
	stored, err := service.store.UpdateApplicationDraft(
		ctx, application, profile, applicationUpdatedAt, profileUpdatedAt,
	)
	if err != nil {
		return ApplicationProgress{}, service.storeFailure("save application draft", err)
	}
	return service.progressFromDraft(stored), nil
}

// RestartAbandonedApplication reactivates the same course-scoped application
// identity and preserves its saved form snapshot. The learner must choose to
// restart; merely reading progress never mutates or resurrects the draft.
func (service *ApplicationEnrollmentService) RestartAbandonedApplication(
	ctx context.Context,
	input ApplicationMutationInput,
) (ApplicationProgress, error) {
	if err := service.available(); err != nil {
		return ApplicationProgress{}, err
	}
	if err := validateUserID("actor_id", input.ActorID); err != nil {
		return ApplicationProgress{}, err
	}
	application, err := service.store.FindApplication(ctx, input.ApplicationID)
	if err != nil {
		return ApplicationProgress{}, service.storeFailure("find abandoned application", err)
	}
	if application.ApplicantUserID != input.ActorID {
		return ApplicationProgress{}, ErrApplicantOwnershipRequired
	}
	if application.Status != ApplicationStatusAbandoned {
		return ApplicationProgress{}, ErrApplicationEnrollmentConflict
	}
	eligible, err := service.identity.IsEligibleApplicant(ctx, input.ActorID)
	if err != nil {
		return ApplicationProgress{}, fmt.Errorf("%w: verify applicant eligibility: %w", ErrApplicationEnrollmentUnavailable, err)
	}
	if !eligible {
		return ApplicationProgress{}, ErrApplicantNotEligible
	}
	cohort, err := service.store.FindCohort(ctx, application.CohortID)
	if err != nil {
		return ApplicationProgress{}, service.storeFailure("find cohort", err)
	}
	course, err := service.store.FindCourse(ctx, application.CourseID)
	if err != nil {
		return ApplicationProgress{}, service.storeFailure("find course", err)
	}
	profile, err := service.store.FindApplicationProfile(ctx, application.ID)
	if err != nil {
		return ApplicationProgress{}, service.storeFailure("find application profile", err)
	}
	now, err := service.mutationTime(application.UpdatedAt, profile.UpdatedAt)
	if err != nil {
		return ApplicationProgress{}, err
	}
	if !cohort.AcceptsApplicationsAt(now) || !course.AcceptsApplications() || course.CohortID != cohort.ID {
		return ApplicationProgress{}, ErrApplicationEnrollmentConflict
	}
	applicationUpdatedAt, profileUpdatedAt := application.UpdatedAt, profile.UpdatedAt
	if err := application.Restart(now); err != nil {
		return ApplicationProgress{}, err
	}
	if err := profile.Replace(ApplicationProfileInput{
		FirstName:       profile.FirstName,
		LastName:        profile.LastName,
		Phone:           profile.Phone,
		CurrentRole:     profile.CurrentRole,
		LearningGoal:    profile.LearningGoal,
		ExperienceLevel: profile.ExperienceLevel,
		HasLaptop:       profile.HasLaptop,
	}, now); err != nil {
		return ApplicationProgress{}, err
	}
	stored, err := service.store.RestartApplicationDraft(
		ctx, application, profile, applicationUpdatedAt, profileUpdatedAt, input.ActorID,
	)
	if err != nil {
		return ApplicationProgress{}, service.storeFailure("restart application draft", err)
	}
	return service.progressFromDraft(stored), nil
}

func (service *ApplicationEnrollmentService) SubmitApplicationForPayment(
	ctx context.Context,
	input ApplicationMutationInput,
) (ApplicationSubmission, error) {
	if err := service.available(); err != nil {
		return ApplicationSubmission{}, err
	}
	if err := validateUserID("actor_id", input.ActorID); err != nil {
		return ApplicationSubmission{}, err
	}
	application, err := service.store.FindApplication(ctx, input.ApplicationID)
	if err != nil {
		return ApplicationSubmission{}, service.storeFailure("find application draft", err)
	}
	if application.ApplicantUserID != input.ActorID {
		return ApplicationSubmission{}, ErrApplicantOwnershipRequired
	}
	if application.Status != ApplicationStatusDraft {
		progress, progressErr := service.loadApplicationProgress(ctx, application, input.ActorID)
		if progressErr != nil || progress.Reservation == nil {
			if progressErr != nil {
				return ApplicationSubmission{}, progressErr
			}
			return ApplicationSubmission{}, ErrApplicationEnrollmentConflict
		}
		return ApplicationSubmission{Application: application, Profile: progress.Profile, Reservation: *progress.Reservation}, nil
	}
	eligible, err := service.identity.IsEligibleApplicant(ctx, input.ActorID)
	if err != nil {
		return ApplicationSubmission{}, fmt.Errorf("%w: verify applicant eligibility: %w", ErrApplicationEnrollmentUnavailable, err)
	}
	if !eligible {
		return ApplicationSubmission{}, ErrApplicantNotEligible
	}
	profile, err := service.store.FindApplicationProfile(ctx, application.ID)
	if err != nil {
		return ApplicationSubmission{}, service.storeFailure("find application profile", err)
	}
	if err := profile.ValidateComplete(); err != nil {
		return ApplicationSubmission{}, err
	}
	cohort, err := service.store.FindCohort(ctx, application.CohortID)
	if err != nil {
		return ApplicationSubmission{}, service.storeFailure("find cohort", err)
	}
	course, err := service.store.FindCourse(ctx, application.CourseID)
	if err != nil {
		return ApplicationSubmission{}, service.storeFailure("find course", err)
	}
	plan := input.PaymentPlan
	if plan == "" {
		plan = application.PaymentPlan
	}
	if plan == PaymentPlanInstallments && !course.InstallmentTerms.Enabled {
		return ApplicationSubmission{}, invalidField("payment_plan", "installments are not available for this course")
	}
	if err := application.SelectPaymentPlan(plan); err != nil {
		return ApplicationSubmission{}, err
	}
	now, err := service.mutationTime(application.UpdatedAt, profile.UpdatedAt)
	if err != nil {
		return ApplicationSubmission{}, err
	}
	expectedApplicationUpdatedAt := application.UpdatedAt
	if err := application.Submit(cohort, course, now); err != nil {
		return ApplicationSubmission{}, err
	}
	reservationID, err := service.newID("seat reservation")
	if err != nil {
		return ApplicationSubmission{}, err
	}
	reservation, err := NewSeatReservation(
		SeatReservationID(reservationID), application, now, now.Add(service.reservationDuration),
	)
	if err != nil {
		return ApplicationSubmission{}, err
	}
	stored, err := service.store.SubmitApplicationForPayment(
		ctx,
		ApplicationSubmission{Application: application, Profile: profile, Reservation: reservation},
		expectedApplicationUpdatedAt, cohort.UpdatedAt, course.UpdatedAt,
	)
	if err != nil {
		return ApplicationSubmission{}, service.storeFailure("submit application for payment", err)
	}
	return stored, nil
}

func (service *ApplicationEnrollmentService) GetApplicationProgress(
	ctx context.Context,
	actorID UserID,
	courseID CourseID,
) (ApplicationProgress, error) {
	if err := service.available(); err != nil {
		return ApplicationProgress{}, err
	}
	if err := validateUserID("actor_id", actorID); err != nil {
		return ApplicationProgress{}, err
	}
	if err := validateCourseID(courseID); err != nil {
		return ApplicationProgress{}, err
	}
	application, err := service.store.FindApplicationByApplicantAndCourse(ctx, actorID, courseID)
	if err != nil {
		return ApplicationProgress{}, service.storeFailure("find application progress", err)
	}
	return service.loadApplicationProgress(ctx, application, actorID)
}

func (service *ApplicationEnrollmentService) progressFromDraft(draft ApplicationDraft) ApplicationProgress {
	missing := draft.Profile.MissingFields()
	next := ApplicationNextActionContinueToPayment
	if len(missing) > 0 {
		next = ApplicationNextActionCompleteForm
	}
	return ApplicationProgress{
		Application: draft.Application, Profile: draft.Profile,
		MissingFields: missing, NextAction: next,
	}
}

func (service *ApplicationEnrollmentService) loadApplicationProgress(
	ctx context.Context,
	application Application,
	actorID UserID,
) (ApplicationProgress, error) {
	if application.ApplicantUserID != actorID {
		return ApplicationProgress{}, ErrApplicantOwnershipRequired
	}
	profile, err := service.store.FindApplicationProfile(ctx, application.ID)
	if err != nil {
		return ApplicationProgress{}, service.storeFailure("find application profile", err)
	}
	progress := ApplicationProgress{Application: application, Profile: profile, MissingFields: profile.MissingFields()}
	if application.Status == ApplicationStatusDraft {
		progress.NextAction = ApplicationNextActionContinueToPayment
		if len(progress.MissingFields) > 0 {
			progress.NextAction = ApplicationNextActionCompleteForm
		}
		return progress, nil
	}
	if application.Status == ApplicationStatusAbandoned {
		progress.NextAction = ApplicationNextActionRestartApplication
		return progress, nil
	}
	reservation, err := service.store.FindSeatReservationByApplication(ctx, application.ID)
	if err != nil {
		return ApplicationProgress{}, service.storeFailure("find seat reservation", err)
	}
	progress.Reservation = &reservation
	switch application.Status {
	case ApplicationStatusPaymentPending:
		now, nowErr := service.now()
		if nowErr != nil {
			return ApplicationProgress{}, nowErr
		}
		if reservation.Status == SeatReservationStatusHeld && now.Before(reservation.ExpiresAt) {
			progress.NextAction = ApplicationNextActionPaymentRequired
		} else {
			progress.NextAction = ApplicationNextActionRenewPayment
		}
	case ApplicationStatusExpired:
		progress.NextAction = ApplicationNextActionRenewPayment
	case ApplicationStatusWithdrawn:
		progress.NextAction = ApplicationNextActionWithdrawn
	case ApplicationStatusSeatConfirmed:
		enrollment, findErr := service.store.FindEnrollmentByApplication(ctx, application.ID)
		if findErr != nil {
			return ApplicationProgress{}, service.storeFailure("find enrollment progress", findErr)
		}
		progress.Enrollment = &enrollment
		if enrollment.Status == EnrollmentStatusPending {
			progress.NextAction = ApplicationNextActionAccessProvisioning
		} else {
			progress.NextAction = ApplicationNextActionEnrolled
		}
	default:
		return ApplicationProgress{}, ErrApplicationEnrollmentConflict
	}
	return progress, nil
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
	if err := validateUserID("payer_user_id", input.PayerUserID); err != nil {
		return Application{}, Enrollment{}, err
	}
	if input.PaidAt.IsZero() {
		return Application{}, Enrollment{}, invalidField("paid_at", "is required")
	}
	application, err := service.store.FindApplication(ctx, input.ApplicationID)
	if err != nil {
		return Application{}, Enrollment{}, service.storeFailure("find application", err)
	}
	if application.ApplicantUserID != input.PayerUserID {
		return Application{}, Enrollment{}, ErrApplicationEnrollmentConflict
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
	if !input.PaidAt.Before(reservation.ExpiresAt) {
		return Application{}, Enrollment{}, ErrSeatReservationExpired
	}
	applicationUpdatedAt := application.UpdatedAt
	reservationUpdatedAt := reservation.UpdatedAt
	if err := reservation.Confirm(input.BillingEventID, input.PaidAt); err != nil {
		return Application{}, Enrollment{}, err
	}
	if err := application.ConfirmSeat(input.PaidAt); err != nil {
		return Application{}, Enrollment{}, err
	}
	id, err := service.newID("enrollment")
	if err != nil {
		return Application{}, Enrollment{}, err
	}
	enrollment, err := NewEnrollment(EnrollmentID(id), application, input.PaidAt)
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

// ActivateEnrollmentFromPayment is the non-admin access-provisioning boundary.
// It is safe to replay only for the same Billing event and payer that confirmed
// the application's seat.
func (service *ApplicationEnrollmentService) ActivateEnrollmentFromPayment(
	ctx context.Context,
	input ActivateEnrollmentFromPaymentInput,
) (Enrollment, error) {
	if err := service.available(); err != nil {
		return Enrollment{}, err
	}
	if err := validateApplicationID(input.ApplicationID); err != nil {
		return Enrollment{}, err
	}
	if err := validateBillingEventID(input.BillingEventID); err != nil {
		return Enrollment{}, err
	}
	if err := validateUserID("payer_user_id", input.PayerUserID); err != nil {
		return Enrollment{}, err
	}
	application, err := service.store.FindApplication(ctx, input.ApplicationID)
	if err != nil {
		return Enrollment{}, service.storeFailure("find application for access activation", err)
	}
	reservation, err := service.store.FindSeatReservationByApplication(ctx, input.ApplicationID)
	if err != nil {
		return Enrollment{}, service.storeFailure("find reservation for access activation", err)
	}
	enrollment, err := service.store.FindEnrollmentByApplication(ctx, input.ApplicationID)
	if err != nil {
		return Enrollment{}, service.storeFailure("find enrollment for access activation", err)
	}
	if application.Status != ApplicationStatusSeatConfirmed ||
		reservation.Status != SeatReservationStatusConfirmed || reservation.BillingEventID == nil ||
		*reservation.BillingEventID != input.BillingEventID ||
		application.ApplicantUserID != input.PayerUserID || reservation.UserID != input.PayerUserID ||
		enrollment.UserID != input.PayerUserID || enrollment.ApplicationID != input.ApplicationID {
		return Enrollment{}, ErrApplicationEnrollmentConflict
	}
	if enrollment.Status == EnrollmentStatusActive {
		return enrollment, nil
	}
	if enrollment.Status != EnrollmentStatusPending {
		return Enrollment{}, ErrApplicationEnrollmentConflict
	}
	activatedAt, err := service.now()
	if err != nil {
		return Enrollment{}, err
	}
	expectedUpdatedAt := enrollment.UpdatedAt
	if err := enrollment.Activate(activatedAt); err != nil {
		return Enrollment{}, err
	}
	stored, err := service.store.ActivateEnrollmentFromPayment(
		ctx, enrollment, expectedUpdatedAt, input.BillingEventID,
	)
	if err != nil {
		return Enrollment{}, service.storeFailure("activate enrollment from payment", err)
	}
	return stored, nil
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

func (service *ApplicationEnrollmentService) ListLearnerEnrollments(
	ctx context.Context,
	actorID UserID,
	limit int,
) ([]LearnerEnrollment, error) {
	if err := service.available(); err != nil {
		return nil, err
	}
	if err := validateUserID("actor_id", actorID); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	enrollments, err := service.store.ListLearnerEnrollments(ctx, actorID, limit)
	if err != nil {
		return nil, service.storeFailure("list learner enrollments", err)
	}
	return enrollments, nil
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

func (service *ApplicationEnrollmentService) mutationTime(after ...time.Time) (time.Time, error) {
	now, err := service.now()
	if err != nil {
		return time.Time{}, err
	}
	for _, previous := range after {
		if !now.After(previous) {
			now = previous.Add(time.Microsecond)
		}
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

// GetApplication returns only the authenticated applicant's own application.
func (service *ApplicationEnrollmentService) GetApplication(ctx context.Context, actor UserID, id ApplicationID) (Application, error) {
	if err := service.available(); err != nil {
		return Application{}, err
	}
	if err := validateUserID("actor_id", actor); err != nil {
		return Application{}, err
	}
	if err := validateApplicationID(id); err != nil {
		return Application{}, err
	}
	application, err := service.store.FindApplication(ctx, id)
	if err != nil {
		return Application{}, service.storeFailure("find owned application", err)
	}
	if application.ApplicantUserID != actor {
		return Application{}, ErrApplicantOwnershipRequired
	}
	return application, nil
}
