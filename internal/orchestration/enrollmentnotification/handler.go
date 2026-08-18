// Package enrollmentnotification coordinates the notification that follows an
// activated Academy enrollment without moving domain ownership into Platform.
package enrollmentnotification

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/notification"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
	"github.com/google/uuid"
)

const (
	EnrollmentTemplate     = "academy.enrollment.confirmed.v1"
	PasswordSetupAction    = "identity.password_setup.v1"
	deliveryFailureReason  = "notification_delivery_failed"
	deliveryCleanupTimeout = 2 * time.Second
)

var (
	ErrInvalidEnrollmentActivatedEvent   = errors.New("invalid enrollment activated event")
	ErrEnrollmentNotificationUnavailable = errors.New("enrollment notification is unavailable")
	ErrEnrollmentNotificationConflict    = errors.New("enrollment notification conflicts with current state")
)

type Academy interface {
	FindEnrollment(context.Context, academy.EnrollmentID) (academy.Enrollment, error)
	FindCourse(context.Context, academy.CourseID) (academy.Course, error)
	FindCohort(context.Context, academy.CohortID) (academy.Cohort, error)
}

type Identity interface {
	FindUser(context.Context, identity.UserID) (identity.User, error)
	IssuePasswordSetup(context.Context, string) (*identity.PasswordSetupDelivery, error)
	RevokePasswordSetup(context.Context, identity.PasswordSetupDelivery, string) error
}

type Handler struct {
	academy  Academy
	identity Identity
	sender   notification.Sender
}

func NewHandler(
	academyReader Academy,
	identityService Identity,
	sender notification.Sender,
) (*Handler, error) {
	if academyReader == nil || identityService == nil || sender == nil {
		return nil, ErrEnrollmentNotificationUnavailable
	}
	return &Handler{academy: academyReader, identity: identityService, sender: sender}, nil
}

func (handler *Handler) Handle(ctx context.Context, event outbox.StoredEvent) error {
	if handler == nil || handler.academy == nil || handler.identity == nil || handler.sender == nil {
		return ErrEnrollmentNotificationUnavailable
	}
	payload, err := decodeEnrollmentActivated(event)
	if err != nil {
		return err
	}
	if err := handler.sender.Ready(ctx); err != nil {
		return fmt.Errorf("%w: delivery readiness: %w", notification.ErrDeliveryUnavailable, err)
	}

	enrollment, err := handler.academy.FindEnrollment(ctx, academy.EnrollmentID(payload.EnrollmentID))
	if err != nil {
		return fmt.Errorf("find activated enrollment %s: %w", payload.EnrollmentID, err)
	}
	if enrollment.ID != academy.EnrollmentID(payload.EnrollmentID) ||
		enrollment.ApplicationID != academy.ApplicationID(payload.ApplicationID) ||
		enrollment.CohortID != academy.CohortID(payload.CohortID) ||
		enrollment.CourseID != academy.CourseID(payload.CourseID) ||
		enrollment.UserID != academy.UserID(payload.UserID) ||
		enrollment.Status != academy.EnrollmentStatusActive ||
		!enrollment.StatusChangedAt.Truncate(time.Microsecond).Equal(event.OccurredAt.Truncate(time.Microsecond)) {
		return ErrEnrollmentNotificationConflict
	}
	course, err := handler.academy.FindCourse(ctx, enrollment.CourseID)
	if err != nil {
		return fmt.Errorf("find enrollment course %s: %w", enrollment.CourseID, err)
	}
	cohort, err := handler.academy.FindCohort(ctx, enrollment.CohortID)
	if err != nil {
		return fmt.Errorf("find enrollment cohort %s: %w", enrollment.CohortID, err)
	}
	if course.ID != enrollment.CourseID || course.CohortID != enrollment.CohortID ||
		cohort.ID != enrollment.CohortID || course.Name == "" || cohort.Name == "" {
		return ErrEnrollmentNotificationConflict
	}
	user, err := handler.identity.FindUser(ctx, identity.UserID(enrollment.UserID))
	if err != nil {
		return fmt.Errorf("find enrolled identity %s: %w", enrollment.UserID, err)
	}
	if user.ID != identity.UserID(enrollment.UserID) ||
		user.Status != identity.UserStatusActive || user.EmailVerifiedAt == nil {
		return ErrEnrollmentNotificationConflict
	}

	delivery, err := handler.identity.IssuePasswordSetup(ctx, user.Email)
	if err != nil {
		return fmt.Errorf("issue setup secret for enrolled identity %s: %w", user.ID, err)
	}
	var action *notification.OneTimeAction
	idempotencyMaterial := []byte("enrollment-confirmation-without-password-setup")
	if delivery != nil {
		if delivery.UserID != user.ID || delivery.Email != user.Email ||
			delivery.SecretID == "" || delivery.ExpiresAt.IsZero() {
			return handler.cancelDelivery(
				ctx, *delivery,
				fmt.Errorf("%w: setup delivery ownership is inconsistent", ErrEnrollmentNotificationConflict),
			)
		}
		secret, secretErr := notification.NewOneTimeSecret(delivery.Token.Encoded())
		if secretErr != nil {
			return handler.cancelDelivery(ctx, *delivery, secretErr)
		}
		idempotencyMaterial = []byte(secret.Fingerprint())
		action = &notification.OneTimeAction{
			Kind: PasswordSetupAction, Secret: secret, ExpiresAt: delivery.ExpiresAt,
		}
	}
	message := notification.Message{
		CorrelationID: event.ID,
		IdempotencyKey: uuid.NewHash(
			sha256.New(), uuid.MustParse(event.ID), idempotencyMaterial, 8,
		).String(),
		Template:  EnrollmentTemplate,
		Recipient: user.Email,
		Parameters: map[string]string{
			"course_name":      course.Name,
			"course_code":      course.Code,
			"cohort_name":      cohort.Name,
			"cohort_code":      cohort.Code,
			"cohort_starts_at": cohort.StartsAt.UTC().Format(time.RFC3339),
		},
		Action: action,
	}
	if err := message.Validate(); err != nil {
		if delivery != nil {
			return handler.cancelDelivery(ctx, *delivery, err)
		}
		return err
	}
	if err := handler.sender.Send(ctx, message); err != nil {
		cause := fmt.Errorf("%w: send enrollment notification: %w", notification.ErrDeliveryUnavailable, err)
		if delivery == nil {
			return cause
		}
		return handler.cancelDelivery(
			ctx, *delivery, cause,
		)
	}
	return nil
}

func (handler *Handler) cancelDelivery(
	ctx context.Context,
	delivery identity.PasswordSetupDelivery,
	cause error,
) error {
	cleanupCtx, cancel := context.WithTimeout(
		context.WithoutCancel(ctx), deliveryCleanupTimeout,
	)
	defer cancel()
	revokeErr := handler.identity.RevokePasswordSetup(
		cleanupCtx, delivery, deliveryFailureReason,
	)
	if revokeErr == nil {
		return cause
	}
	return errors.Join(
		cause,
		fmt.Errorf("revoke failed setup delivery for identity %s: %w", delivery.UserID, revokeErr),
	)
}

type enrollmentActivatedPayload struct {
	Operation      string `json:"operation"`
	ApplicationID  string `json:"applicationId"`
	EnrollmentID   string `json:"enrollmentId"`
	BillingEventID string `json:"billingEventId"`
	CohortID       string `json:"cohortId"`
	CourseID       string `json:"courseId"`
	UserID         string `json:"userId"`
	Status         string `json:"status"`
}

func decodeEnrollmentActivated(event outbox.StoredEvent) (enrollmentActivatedPayload, error) {
	if event.Type != academy.AcademyEnrollmentActivatedEventType || event.Version != 1 ||
		event.Source != "kybern-api/academy" || !canonicalUUID(event.ID) ||
		!canonicalUUID(event.Subject) || event.OccurredAt.IsZero() || len(event.Payload) == 0 {
		return enrollmentActivatedPayload{}, ErrInvalidEnrollmentActivatedEvent
	}
	decoder := json.NewDecoder(bytes.NewReader(event.Payload))
	decoder.DisallowUnknownFields()
	var payload enrollmentActivatedPayload
	if err := decoder.Decode(&payload); err != nil {
		return enrollmentActivatedPayload{}, fmt.Errorf("%w: decode payload", ErrInvalidEnrollmentActivatedEvent)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return enrollmentActivatedPayload{}, fmt.Errorf("%w: trailing payload content", ErrInvalidEnrollmentActivatedEvent)
	}
	for _, value := range []string{
		payload.ApplicationID, payload.EnrollmentID, payload.BillingEventID,
		payload.CohortID, payload.CourseID, payload.UserID,
	} {
		if !canonicalUUID(value) {
			return enrollmentActivatedPayload{}, ErrInvalidEnrollmentActivatedEvent
		}
	}
	if payload.Operation != "enrollment_activated" || payload.Status != "active" ||
		payload.EnrollmentID != event.Subject {
		return enrollmentActivatedPayload{}, ErrInvalidEnrollmentActivatedEvent
	}
	return payload, nil
}

func canonicalUUID(value string) bool {
	parsed, err := uuid.Parse(value)
	return err == nil && parsed.String() == value
}
