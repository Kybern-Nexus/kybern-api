package paidenrollment

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
)

const (
	handlerEventID       = "a1000000-0000-4000-8000-000000000001"
	handlerPaymentID     = "a2000000-0000-4000-8000-000000000002"
	handlerTransactionID = "a3000000-0000-4000-8000-000000000003"
	handlerReceiptID     = "a4000000-0000-4000-8000-000000000004"
	handlerAllocationID  = "a5000000-0000-4000-8000-000000000005"
	handlerUserID        = "a6000000-0000-4000-8000-000000000006"
	handlerApplicationID = "a7000000-0000-4000-8000-000000000007"
	handlerEnrollmentID  = "a8000000-0000-4000-8000-000000000008"
)

func TestHandlerConvergesPaidApplicationIdentityAndEnrollment(t *testing.T) {
	event := paymentReceivedEvent(t, billing.PaymentStatusPaid, 25_000_000)
	academyPort := &academyStub{
		application: academy.Application{
			ID: handlerApplicationID, ApplicantUserID: handlerUserID,
		},
		enrollment: academy.Enrollment{
			ID: handlerEnrollmentID, ApplicationID: handlerApplicationID,
			UserID: handlerUserID, Status: academy.EnrollmentStatusPending,
		},
	}
	identityPort := &identityStub{}
	handler, err := NewHandler(academyPort, identityPort)
	if err != nil {
		t.Fatalf("NewHandler() error = %v", err)
	}

	if err := handler.Handle(context.Background(), event); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if academyPort.confirmCalls != 1 || academyPort.activateCalls != 1 || identityPort.calls != 1 ||
		academyPort.confirmInput.ApplicationID != handlerApplicationID ||
		academyPort.confirmInput.BillingEventID != handlerEventID ||
		academyPort.confirmInput.PayerUserID != handlerUserID ||
		!academyPort.confirmInput.PaidAt.Equal(event.OccurredAt) ||
		identityPort.input.UserID != handlerUserID || identityPort.input.CausationID != handlerEventID {
		t.Fatalf("handler calls = academy %+v identity %+v", academyPort, identityPort)
	}
}

func TestHandlerAcknowledgesPartialPaymentWithoutGrantingAccess(t *testing.T) {
	event := paymentReceivedEvent(t, billing.PaymentStatusPartiallyPaid, 10_000_000)
	academyPort := &academyStub{}
	identityPort := &identityStub{}
	handler, err := NewHandler(academyPort, identityPort)
	if err != nil {
		t.Fatalf("NewHandler() error = %v", err)
	}
	if err := handler.Handle(context.Background(), event); err != nil {
		t.Fatalf("partial Handle() error = %v", err)
	}
	if academyPort.confirmCalls != 0 || academyPort.activateCalls != 0 || identityPort.calls != 0 {
		t.Fatalf("partial payment mutated access: academy=%+v identity=%+v", academyPort, identityPort)
	}
}

func TestHandlerRejectsMalformedOrInconsistentPaymentEvent(t *testing.T) {
	event := paymentReceivedEvent(t, billing.PaymentStatusPaid, 25_000_000)
	event.Subject = "a9000000-0000-4000-8000-000000000009"
	handler, err := NewHandler(&academyStub{}, &identityStub{})
	if err != nil {
		t.Fatalf("NewHandler() error = %v", err)
	}
	if err := handler.Handle(context.Background(), event); !errors.Is(err, ErrInvalidPaymentReceivedEvent) {
		t.Fatalf("inconsistent Handle() error = %v", err)
	}

	event = paymentReceivedEvent(t, billing.PaymentStatusPaid, 25_000_000)
	event.Payload = append(event.Payload[:len(event.Payload)-1], []byte(`,"unexpected":true}`)...)
	if err := handler.Handle(context.Background(), event); !errors.Is(err, ErrInvalidPaymentReceivedEvent) {
		t.Fatalf("unknown-field Handle() error = %v", err)
	}
}

func paymentReceivedEvent(
	t *testing.T,
	status billing.PaymentStatus,
	allocated int64,
) outbox.StoredEvent {
	t.Helper()
	receivedAt := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	payload, err := json.Marshal(billing.PaymentReceivedEventPayload{
		PaymentID: handlerPaymentID, TransactionID: handlerTransactionID,
		ReceiptID: handlerReceiptID, AllocationID: handlerAllocationID,
		PayerUserID: handlerUserID, Purpose: billing.PaymentPurposeAcademyEnrollment,
		SubjectID: handlerApplicationID, AmountReceivedMinor: allocated,
		AmountDueMinor: 25_000_000, AllocatedMinor: allocated,
		Currency: billing.CurrencyNGN, PaymentStatus: status, ReceivedAt: receivedAt,
	})
	if err != nil {
		t.Fatalf("encode payment event: %v", err)
	}
	return outbox.StoredEvent{
		Event: outbox.Event{
			Type: billing.PaymentReceivedEventType, Version: 1,
			Source: "kybern-api/billing", Subject: handlerPaymentID,
			Payload: payload, OccurredAt: receivedAt,
		},
		ID: handlerEventID, Status: outbox.StatusPending,
	}
}

type academyStub struct {
	application   academy.Application
	enrollment    academy.Enrollment
	confirmInput  academy.ConfirmApplicationPaymentInput
	activateInput academy.ActivateEnrollmentFromPaymentInput
	confirmErr    error
	activateErr   error
	confirmCalls  int
	activateCalls int
}

func (stub *academyStub) ConfirmApplicationPayment(
	_ context.Context,
	input academy.ConfirmApplicationPaymentInput,
) (academy.Application, academy.Enrollment, error) {
	stub.confirmCalls++
	stub.confirmInput = input
	return stub.application, stub.enrollment, stub.confirmErr
}

func (stub *academyStub) ActivateEnrollmentFromPayment(
	_ context.Context,
	input academy.ActivateEnrollmentFromPaymentInput,
) (academy.Enrollment, error) {
	stub.activateCalls++
	stub.activateInput = input
	activated := stub.enrollment
	activated.Status = academy.EnrollmentStatusActive
	return activated, stub.activateErr
}

type identityStub struct {
	input identity.ProvisionStudentInput
	err   error
	calls int
}

func (stub *identityStub) ProvisionStudent(
	_ context.Context,
	input identity.ProvisionStudentInput,
) (identity.StudentProvisioning, error) {
	stub.calls++
	stub.input = input
	return identity.StudentProvisioning{}, stub.err
}
