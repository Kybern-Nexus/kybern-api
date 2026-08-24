// Package enrollmentbilling composes Academy ownership/access state with the
// Billing-owned financial ledger for learner-facing billing reads.
package enrollmentbilling

import (
	"context"
	"errors"
	"fmt"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/billing"
)

var (
	ErrUnavailable = errors.New("enrollment billing is unavailable")
	ErrForbidden   = errors.New("enrollment billing belongs to another learner")
	ErrConflict    = errors.New("enrollment billing conflicts with enrollment state")
)

type AcademyStore interface {
	FindEnrollment(context.Context, academy.EnrollmentID) (academy.Enrollment, error)
}

type BillingStore interface {
	FindPaymentSummaryBySubject(context.Context, billing.PaymentPurpose, billing.SubjectID) (billing.PaymentSummary, error)
}

type Summary struct {
	Billing       billing.PaymentSummary
	PaymentLocked bool
}

type Service struct {
	academy AcademyStore
	billing BillingStore
}

func NewService(academyStore AcademyStore, billingStore BillingStore) (*Service, error) {
	if academyStore == nil || billingStore == nil {
		return nil, ErrUnavailable
	}
	return &Service{academy: academyStore, billing: billingStore}, nil
}

func NewPostgreSQLService(db interface {
	academy.AdministrationDatabase
	billing.PaymentInitializationDatabase
}) (*Service, error) {
	if db == nil {
		return nil, ErrUnavailable
	}
	return NewService(
		academy.NewPostgreSQLApplicationEnrollmentStore(db),
		billing.NewPostgreSQLPaymentSummaryStore(db),
	)
}

func (service *Service) Get(ctx context.Context, actorID academy.UserID, enrollmentID academy.EnrollmentID) (Summary, error) {
	if service == nil || service.academy == nil || service.billing == nil {
		return Summary{}, ErrUnavailable
	}
	enrollment, err := service.academy.FindEnrollment(ctx, enrollmentID)
	if err != nil {
		if errors.Is(err, academy.ErrEnrollmentNotFound) {
			return Summary{}, ErrConflict
		}
		return Summary{}, fmt.Errorf("%w: find enrollment", ErrUnavailable)
	}
	if enrollment.UserID != actorID {
		return Summary{}, ErrForbidden
	}
	summary, err := service.billing.FindPaymentSummaryBySubject(ctx, billing.PaymentPurposeAcademyEnrollment, billing.SubjectID(enrollment.ApplicationID))
	if err != nil {
		if errors.Is(err, billing.ErrPaymentNotFound) || errors.Is(err, billing.ErrInvalidModel) {
			return Summary{}, ErrConflict
		}
		return Summary{}, fmt.Errorf("%w: find payment", ErrUnavailable)
	}
	return Summary{Billing: summary, PaymentLocked: enrollment.PaymentLockID != nil}, nil
}
