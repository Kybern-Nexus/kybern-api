// Package paidenrollment coordinates the paid-enrollment vertical slice across
// Billing, Academy, and Identity without moving domain ownership between them.
package paidenrollment

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
	"github.com/google/uuid"
)

var (
	ErrInvalidPaymentReceivedEvent = errors.New("invalid payment received event")
	ErrPaidEnrollmentUnavailable   = errors.New("paid enrollment handler is unavailable")
)

type Academy interface {
	ConfirmApplicationPayment(
		context.Context,
		academy.ConfirmApplicationPaymentInput,
	) (academy.Application, academy.Enrollment, error)
	ActivateEnrollmentFromPayment(
		context.Context,
		academy.ActivateEnrollmentFromPaymentInput,
	) (academy.Enrollment, error)
}

type Identity interface {
	ProvisionStudent(
		context.Context,
		identity.ProvisionStudentInput,
	) (identity.StudentProvisioning, error)
}

type InitialAccessPolicy interface {
	ShouldActivate(context.Context, string, billing.PaymentID, billing.PaymentStatus) (bool, error)
}

type Handler struct {
	academy  Academy
	identity Identity
	policy   InitialAccessPolicy
}

func NewHandlerWithPolicy(academyService Academy, identityService Identity, policy InitialAccessPolicy) (*Handler, error) {
	handler, err := NewHandler(academyService, identityService)
	if err != nil {
		return nil, err
	}
	if policy == nil {
		return nil, ErrPaidEnrollmentUnavailable
	}
	handler.policy = policy
	return handler, nil
}

func NewHandler(academyService Academy, identityService Identity) (*Handler, error) {
	if academyService == nil || identityService == nil {
		return nil, ErrPaidEnrollmentUnavailable
	}
	return &Handler{academy: academyService, identity: identityService}, nil
}

func (handler *Handler) Handle(
	ctx context.Context,
	event outbox.StoredEvent,
) error {
	if handler == nil || handler.academy == nil || handler.identity == nil {
		return ErrPaidEnrollmentUnavailable
	}
	payload, err := decodePaymentReceived(event)
	if err != nil {
		return err
	}
	if payload.Purpose != billing.PaymentPurposeAcademyEnrollment {
		return nil
	}
	activate := payload.PaymentStatus == billing.PaymentStatusPaid
	if handler.policy != nil {
		activate, err = handler.policy.ShouldActivate(ctx, event.ID, payload.PaymentID, payload.PaymentStatus)
		if err != nil {
			return fmt.Errorf("evaluate initial access payment: %w", err)
		}
	}
	if !activate {
		return nil
	}
	application, enrollment, err := handler.academy.ConfirmApplicationPayment(
		ctx,
		academy.ConfirmApplicationPaymentInput{
			ApplicationID:  academy.ApplicationID(payload.SubjectID),
			BillingEventID: academy.BillingEventID(event.ID),
			PayerUserID:    academy.UserID(payload.PayerUserID),
			PaidAt:         payload.ReceivedAt,
		},
	)
	if err != nil {
		return fmt.Errorf("confirm paid application %s: %w", payload.SubjectID, err)
	}
	if application.ID != academy.ApplicationID(payload.SubjectID) ||
		application.ApplicantUserID != academy.UserID(payload.PayerUserID) ||
		enrollment.ApplicationID != application.ID ||
		enrollment.UserID != application.ApplicantUserID {
		return fmt.Errorf("%w: Academy confirmation returned inconsistent ownership", ErrPaidEnrollmentUnavailable)
	}
	if _, err := handler.identity.ProvisionStudent(ctx, identity.ProvisionStudentInput{
		UserID: identity.UserID(payload.PayerUserID), CausationID: event.ID,
	}); err != nil {
		return fmt.Errorf("provision student identity %s: %w", payload.PayerUserID, err)
	}
	activated, err := handler.academy.ActivateEnrollmentFromPayment(
		ctx,
		academy.ActivateEnrollmentFromPaymentInput{
			ApplicationID:  application.ID,
			BillingEventID: academy.BillingEventID(event.ID),
			PayerUserID:    application.ApplicantUserID,
		},
	)
	if err != nil {
		return fmt.Errorf("activate paid enrollment %s: %w", enrollment.ID, err)
	}
	if activated.ID != enrollment.ID || !activated.CanAccess() {
		return fmt.Errorf("%w: Academy activation returned inconsistent enrollment", ErrPaidEnrollmentUnavailable)
	}
	return nil
}

func decodePaymentReceived(
	event outbox.StoredEvent,
) (billing.PaymentReceivedEventPayload, error) {
	if event.Type != billing.PaymentReceivedEventType || event.Version != 1 ||
		event.Source != "kybern-api/billing" || !canonicalUUID(event.ID) ||
		!canonicalUUID(event.Subject) || event.OccurredAt.IsZero() || len(event.Payload) == 0 {
		return billing.PaymentReceivedEventPayload{}, ErrInvalidPaymentReceivedEvent
	}
	decoder := json.NewDecoder(bytes.NewReader(event.Payload))
	decoder.DisallowUnknownFields()
	var payload billing.PaymentReceivedEventPayload
	if err := decoder.Decode(&payload); err != nil {
		return billing.PaymentReceivedEventPayload{}, fmt.Errorf("%w: decode payload", ErrInvalidPaymentReceivedEvent)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return billing.PaymentReceivedEventPayload{}, fmt.Errorf("%w: trailing payload content", ErrInvalidPaymentReceivedEvent)
	}
	for _, value := range []string{
		string(payload.PaymentID), string(payload.TransactionID), string(payload.ReceiptID),
		string(payload.AllocationID), string(payload.PayerUserID), string(payload.SubjectID),
	} {
		if !canonicalUUID(value) {
			return billing.PaymentReceivedEventPayload{}, ErrInvalidPaymentReceivedEvent
		}
	}
	if string(payload.PaymentID) != event.Subject ||
		payload.Purpose != billing.PaymentPurposeAcademyEnrollment ||
		(payload.PaymentStatus != billing.PaymentStatusPartiallyPaid && payload.PaymentStatus != billing.PaymentStatusPaid) ||
		payload.AmountReceivedMinor < 1 || payload.AmountDueMinor < 1 ||
		payload.AllocatedMinor < payload.AmountReceivedMinor ||
		payload.AllocatedMinor > payload.AmountDueMinor || payload.Currency != billing.CurrencyNGN ||
		payload.ReceivedAt.IsZero() ||
		!payload.ReceivedAt.Truncate(time.Microsecond).Equal(event.OccurredAt.Truncate(time.Microsecond)) {
		return billing.PaymentReceivedEventPayload{}, ErrInvalidPaymentReceivedEvent
	}
	if payload.PaymentStatus == billing.PaymentStatusPaid && payload.AllocatedMinor != payload.AmountDueMinor {
		return billing.PaymentReceivedEventPayload{}, ErrInvalidPaymentReceivedEvent
	}
	if payload.PaymentStatus == billing.PaymentStatusPartiallyPaid && payload.AllocatedMinor >= payload.AmountDueMinor {
		return billing.PaymentReceivedEventPayload{}, ErrInvalidPaymentReceivedEvent
	}
	return payload, nil
}

func canonicalUUID(value string) bool {
	parsed, err := uuid.Parse(value)
	return err == nil && parsed.String() == value
}
