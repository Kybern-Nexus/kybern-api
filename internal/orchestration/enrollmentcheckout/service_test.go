package enrollmentcheckout

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
)

const (
	checkoutActorID       = academy.UserID("71000000-0000-4000-8000-000000000001")
	checkoutOtherActorID  = academy.UserID("71000000-0000-4000-8000-000000000002")
	checkoutApplicationID = academy.ApplicationID("72000000-0000-4000-8000-000000000001")
	checkoutCourseID      = academy.CourseID("73000000-0000-4000-8000-000000000001")
)

func TestInitializeDerivesTrustedCheckoutInputs(t *testing.T) {
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	academyStore := checkoutAcademyStub{
		application: academy.Application{ID: checkoutApplicationID, ApplicantUserID: checkoutActorID, CourseID: checkoutCourseID, Status: academy.ApplicationStatusPaymentPending},
		reservation: academy.SeatReservation{ApplicationID: checkoutApplicationID, UserID: checkoutActorID, CourseID: checkoutCourseID, Status: academy.SeatReservationStatusHeld, ExpiresAt: now.Add(20 * time.Minute)},
		course:      academy.Course{ID: checkoutCourseID, TuitionAmountMinor: 25_000_000},
	}
	initializer := &checkoutBillingStub{result: billing.PaymentInitialization{Payment: billing.Payment{ID: "74000000-0000-4000-8000-000000000001"}}}
	service, err := NewService(academyStore, checkoutIdentityStub{user: identity.User{ID: identity.UserID(checkoutActorID), Email: "student@example.com", Status: identity.UserStatusPending}}, initializer, checkoutClock{now: now})
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}

	result, err := service.Initialize(context.Background(), checkoutActorID, checkoutApplicationID)
	if err != nil {
		t.Fatalf("Initialize() error = %v", err)
	}
	if result.Payment.ID != initializer.result.Payment.ID {
		t.Fatalf("Initialize() result = %+v", result)
	}
	if initializer.input.PayerUserID != billing.UserID(checkoutActorID) || initializer.input.SubjectID != billing.SubjectID(checkoutApplicationID) || initializer.input.CustomerEmail != "student@example.com" || initializer.input.AmountDue.MinorUnits != 25_000_000 || initializer.input.AmountDue.Currency != billing.CurrencyNGN {
		t.Fatalf("trusted Billing input = %+v", initializer.input)
	}
}

func TestInitializeRejectsOwnershipReservationAndPricingConflicts(t *testing.T) {
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	base := checkoutAcademyStub{
		application: academy.Application{ID: checkoutApplicationID, ApplicantUserID: checkoutActorID, CourseID: checkoutCourseID, Status: academy.ApplicationStatusPaymentPending},
		reservation: academy.SeatReservation{ApplicationID: checkoutApplicationID, UserID: checkoutActorID, CourseID: checkoutCourseID, Status: academy.SeatReservationStatusHeld, ExpiresAt: now.Add(time.Minute)},
		course:      academy.Course{ID: checkoutCourseID, TuitionAmountMinor: 1},
	}
	tests := []struct {
		name   string
		actor  academy.UserID
		mutate func(*checkoutAcademyStub)
		want   error
	}{
		{name: "wrong owner", actor: checkoutOtherActorID, want: ErrForbidden},
		{name: "expired hold", actor: checkoutActorID, mutate: func(store *checkoutAcademyStub) { store.reservation.ExpiresAt = now }, want: ErrConflict},
		{name: "missing server price", actor: checkoutActorID, mutate: func(store *checkoutAcademyStub) { store.course.TuitionAmountMinor = 0 }, want: ErrConflict},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store := base
			if test.mutate != nil {
				test.mutate(&store)
			}
			initializer := &checkoutBillingStub{}
			service, err := NewService(store, checkoutIdentityStub{user: identity.User{ID: identity.UserID(checkoutActorID), Email: "student@example.com", Status: identity.UserStatusPending}}, initializer, checkoutClock{now: now})
			if err != nil {
				t.Fatalf("NewService() error = %v", err)
			}
			_, err = service.Initialize(context.Background(), test.actor, checkoutApplicationID)
			if !errors.Is(err, test.want) {
				t.Fatalf("Initialize() error = %v, want %v", err, test.want)
			}
			if initializer.calls != 0 {
				t.Fatalf("Billing calls = %d", initializer.calls)
			}
		})
	}
}

type checkoutAcademyStub struct {
	application academy.Application
	reservation academy.SeatReservation
	course      academy.Course
	err         error
}

func (stub checkoutAcademyStub) FindApplication(context.Context, academy.ApplicationID) (academy.Application, error) {
	return stub.application, stub.err
}
func (stub checkoutAcademyStub) FindSeatReservationByApplication(context.Context, academy.ApplicationID) (academy.SeatReservation, error) {
	return stub.reservation, stub.err
}
func (stub checkoutAcademyStub) FindCourse(context.Context, academy.CourseID) (academy.Course, error) {
	return stub.course, stub.err
}
func (stub checkoutAcademyStub) FindCohort(context.Context, academy.CohortID) (academy.Cohort, error) {
	return academy.Cohort{}, stub.err
}
func (stub checkoutAcademyStub) FindEnrollment(context.Context, academy.EnrollmentID) (academy.Enrollment, error) {
	return academy.Enrollment{}, stub.err
}

type checkoutIdentityStub struct {
	user identity.User
	err  error
}

func (stub checkoutIdentityStub) FindByID(context.Context, identity.UserID) (identity.User, error) {
	return stub.user, stub.err
}

type checkoutBillingStub struct {
	input  billing.InitializePaymentInput
	result billing.PaymentInitialization
	err    error
	calls  int
}

func (stub *checkoutBillingStub) Initialize(_ context.Context, input billing.InitializePaymentInput) (billing.PaymentInitialization, error) {
	stub.calls++
	stub.input = input
	return stub.result, stub.err
}
func (stub *checkoutBillingStub) InitializeNextInstallment(_ context.Context, _ billing.InitializeNextInstallmentInput) (billing.PaymentInitialization, error) {
	return stub.result, stub.err
}

type checkoutClock struct{ now time.Time }

func (clock checkoutClock) Now() time.Time { return clock.now }
