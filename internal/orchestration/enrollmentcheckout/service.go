// Package enrollmentcheckout composes Academy ownership and pricing, Identity
// contact data, and Billing payment initialization without moving those rules
// into the Gateway transport.
package enrollmentcheckout

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
)

var (
	ErrUnavailable = errors.New("enrollment checkout is unavailable")
	ErrForbidden   = errors.New("enrollment checkout belongs to another applicant")
	ErrConflict    = errors.New("enrollment checkout conflicts with application state")
)

type AcademyStore interface {
	FindApplication(context.Context, academy.ApplicationID) (academy.Application, error)
	FindSeatReservationByApplication(context.Context, academy.ApplicationID) (academy.SeatReservation, error)
	FindCourse(context.Context, academy.CourseID) (academy.Course, error)
	FindCohort(context.Context, academy.CohortID) (academy.Cohort, error)
	FindEnrollment(context.Context, academy.EnrollmentID) (academy.Enrollment, error)
}

type IdentityStore interface {
	FindByID(context.Context, identity.UserID) (identity.User, error)
}

type BillingInitializer interface {
	Initialize(context.Context, billing.InitializePaymentInput) (billing.PaymentInitialization, error)
	InitializeNextInstallment(context.Context, billing.InitializeNextInstallmentInput) (billing.PaymentInitialization, error)
}

func (service *Service) InitializeInstallment(ctx context.Context, actorID academy.UserID, enrollmentID academy.EnrollmentID) (billing.PaymentInitialization, error) {
	if service == nil {
		return billing.PaymentInitialization{}, ErrUnavailable
	}
	enrollment, err := service.academy.FindEnrollment(ctx, enrollmentID)
	if err != nil {
		return billing.PaymentInitialization{}, mapDependency("find enrollment", err)
	}
	if enrollment.UserID != actorID {
		return billing.PaymentInitialization{}, ErrForbidden
	}
	if enrollment.Status != academy.EnrollmentStatusActive && enrollment.Status != academy.EnrollmentStatusSuspended {
		return billing.PaymentInitialization{}, ErrConflict
	}
	application, err := service.academy.FindApplication(ctx, enrollment.ApplicationID)
	if err != nil {
		return billing.PaymentInitialization{}, mapDependency("find application", err)
	}
	if application.PaymentPlan != academy.PaymentPlanInstallments || application.Status != academy.ApplicationStatusSeatConfirmed {
		return billing.PaymentInitialization{}, ErrConflict
	}
	user, err := service.identity.FindByID(ctx, identity.UserID(actorID))
	if err != nil {
		return billing.PaymentInitialization{}, mapDependency("find learner identity", err)
	}
	if user.Status != identity.UserStatusActive {
		return billing.PaymentInitialization{}, ErrForbidden
	}
	return service.billing.InitializeNextInstallment(ctx, billing.InitializeNextInstallmentInput{PayerUserID: billing.UserID(actorID), SubjectID: billing.SubjectID(application.ID), CustomerEmail: user.Email})
}

type Clock interface{ Now() time.Time }

type Service struct {
	academy  AcademyStore
	identity IdentityStore
	billing  BillingInitializer
	clock    Clock
}

func NewService(academyStore AcademyStore, identityStore IdentityStore, billingInitializer BillingInitializer, clock Clock) (*Service, error) {
	if academyStore == nil || identityStore == nil || billingInitializer == nil || clock == nil {
		return nil, ErrUnavailable
	}
	return &Service{academy: academyStore, identity: identityStore, billing: billingInitializer, clock: clock}, nil
}

func (service *Service) Initialize(ctx context.Context, actorID academy.UserID, applicationID academy.ApplicationID) (billing.PaymentInitialization, error) {
	if service == nil || service.academy == nil || service.identity == nil || service.billing == nil || service.clock == nil {
		return billing.PaymentInitialization{}, ErrUnavailable
	}
	application, err := service.academy.FindApplication(ctx, applicationID)
	if err != nil {
		return billing.PaymentInitialization{}, mapDependency("find application", err)
	}
	if application.ApplicantUserID != actorID {
		return billing.PaymentInitialization{}, ErrForbidden
	}
	if application.Status != academy.ApplicationStatusPaymentPending {
		return billing.PaymentInitialization{}, ErrConflict
	}
	reservation, err := service.academy.FindSeatReservationByApplication(ctx, application.ID)
	if err != nil {
		return billing.PaymentInitialization{}, mapDependency("find reservation", err)
	}
	now := service.clock.Now().UTC()
	if reservation.Status != academy.SeatReservationStatusHeld || !now.Before(reservation.ExpiresAt) ||
		reservation.UserID != actorID || reservation.CourseID != application.CourseID {
		return billing.PaymentInitialization{}, ErrConflict
	}
	course, err := service.academy.FindCourse(ctx, application.CourseID)
	if err != nil {
		return billing.PaymentInitialization{}, mapDependency("find course", err)
	}
	if course.TuitionAmountMinor <= 0 {
		return billing.PaymentInitialization{}, ErrConflict
	}
	amountDue := billing.Money{MinorUnits: course.TuitionAmountMinor, Currency: billing.CurrencyNGN}
	collection := amountDue
	var installmentTerms *billing.InstallmentPlanTerms
	if application.PaymentPlan == academy.PaymentPlanInstallments {
		if !course.InstallmentTerms.Enabled {
			return billing.PaymentInitialization{}, ErrConflict
		}
		cohort, cohortErr := service.academy.FindCohort(ctx, application.CohortID)
		if cohortErr != nil {
			return billing.PaymentInitialization{}, mapDependency("find cohort", cohortErr)
		}
		collection = billing.Money{MinorUnits: course.InstallmentTerms.InitialAmountMinor, Currency: billing.CurrencyNGN}
		installmentTerms = &billing.InstallmentPlanTerms{InitialAmount: collection, Count: course.InstallmentTerms.Count, IntervalDays: course.InstallmentTerms.IntervalDays, GraceDays: course.InstallmentTerms.GraceDays, CohortStartsAt: cohort.StartsAt}
	}
	user, err := service.identity.FindByID(ctx, identity.UserID(actorID))
	if err != nil {
		return billing.PaymentInitialization{}, mapDependency("find applicant identity", err)
	}
	if user.Status != identity.UserStatusPending && user.Status != identity.UserStatusActive {
		return billing.PaymentInitialization{}, ErrForbidden
	}
	initialized, err := service.billing.Initialize(ctx, billing.InitializePaymentInput{
		PayerUserID: billing.UserID(actorID), SubjectID: billing.SubjectID(application.ID),
		CustomerEmail: user.Email,
		AmountDue:     amountDue, CollectionAmount: collection, InstallmentTerms: installmentTerms,
	})
	if err != nil {
		return billing.PaymentInitialization{}, err
	}
	return initialized, nil
}

func mapDependency(operation string, err error) error {
	if errors.Is(err, academy.ErrApplicationNotFound) || errors.Is(err, academy.ErrSeatReservationNotFound) ||
		errors.Is(err, academy.ErrCourseNotFound) || errors.Is(err, academy.ErrCohortNotFound) || errors.Is(err, academy.ErrEnrollmentNotFound) {
		return fmt.Errorf("%w: %s", ErrConflict, operation)
	}
	if errors.Is(err, identity.ErrUserNotFound) {
		return fmt.Errorf("%w: %s", ErrForbidden, operation)
	}
	return fmt.Errorf("%w: %s", ErrUnavailable, operation)
}

type utcClock struct{}

func (utcClock) Now() time.Time { return time.Now().UTC() }
