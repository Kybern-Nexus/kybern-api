package enrollmentbilling

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/billing"
)

const (
	billingActorID       = academy.UserID("e1000000-0000-4000-8000-000000000001")
	billingOtherActorID  = academy.UserID("e2000000-0000-4000-8000-000000000002")
	billingEnrollmentID  = academy.EnrollmentID("e3000000-0000-4000-8000-000000000003")
	billingApplicationID = academy.ApplicationID("e4000000-0000-4000-8000-000000000004")
)

func TestGetComposesOwnedEnrollmentAndBillingSummary(t *testing.T) {
	lock := academy.EnrollmentPaymentLockID("e5000000-0000-4000-8000-000000000005")
	store := &summaryBillingStub{summary: testPaymentSummary(t)}
	service, err := NewService(summaryAcademyStub{enrollment: academy.Enrollment{ID: billingEnrollmentID, ApplicationID: billingApplicationID, UserID: billingActorID, PaymentLockID: &lock}}, store)
	if err != nil {
		t.Fatalf("NewService() error = %v", err)
	}
	result, err := service.Get(context.Background(), billingActorID, billingEnrollmentID)
	if err != nil || !result.PaymentLocked || result.Billing.Payment.ID == "" {
		t.Fatalf("Get() = %+v, %v", result, err)
	}
	if store.subject != billing.SubjectID(billingApplicationID) {
		t.Fatalf("Billing subject = %s", store.subject)
	}
}

func TestGetRejectsAnotherLearnerBeforeReadingBilling(t *testing.T) {
	store := &summaryBillingStub{}
	service, _ := NewService(summaryAcademyStub{enrollment: academy.Enrollment{ID: billingEnrollmentID, ApplicationID: billingApplicationID, UserID: billingActorID}}, store)
	_, err := service.Get(context.Background(), billingOtherActorID, billingEnrollmentID)
	if !errors.Is(err, ErrForbidden) || store.calls != 0 {
		t.Fatalf("Get() error = %v, Billing calls = %d", err, store.calls)
	}
}

func TestGetMapsMissingFinancialStateToConflict(t *testing.T) {
	store := &summaryBillingStub{err: billing.ErrPaymentNotFound}
	service, _ := NewService(summaryAcademyStub{enrollment: academy.Enrollment{ID: billingEnrollmentID, ApplicationID: billingApplicationID, UserID: billingActorID}}, store)
	_, err := service.Get(context.Background(), billingActorID, billingEnrollmentID)
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("Get() error = %v", err)
	}
}

type summaryAcademyStub struct {
	enrollment academy.Enrollment
	err        error
}

func (stub summaryAcademyStub) FindEnrollment(context.Context, academy.EnrollmentID) (academy.Enrollment, error) {
	return stub.enrollment, stub.err
}

type summaryBillingStub struct {
	summary billing.PaymentSummary
	err     error
	subject billing.SubjectID
	calls   int
}

func (stub *summaryBillingStub) FindPaymentSummaryBySubject(_ context.Context, _ billing.PaymentPurpose, subject billing.SubjectID) (billing.PaymentSummary, error) {
	stub.calls++
	stub.subject = subject
	return stub.summary, stub.err
}

func testPaymentSummary(t *testing.T) billing.PaymentSummary {
	t.Helper()
	now := time.Date(2026, 8, 24, 12, 0, 0, 0, time.UTC)
	payment, err := billing.NewPayment("e6000000-0000-4000-8000-000000000006", billing.UserID(billingActorID), billing.PaymentPurposeAcademyEnrollment, billing.SubjectID(billingApplicationID), billing.Money{MinorUnits: 25_000_000, Currency: billing.CurrencyNGN}, now)
	if err != nil {
		t.Fatalf("NewPayment() error = %v", err)
	}
	return billing.PaymentSummary{Payment: payment, Remaining: payment.AmountDue}
}
