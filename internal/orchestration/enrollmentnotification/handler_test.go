package enrollmentnotification

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/notification"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
)

const (
	notificationEventID       = "a7000000-0000-4000-8000-000000000007"
	notificationApplicationID = "a1000000-0000-4000-8000-000000000001"
	notificationEnrollmentID  = "a2000000-0000-4000-8000-000000000002"
	notificationBillingID     = "a3000000-0000-4000-8000-000000000003"
	notificationCohortID      = "a4000000-0000-4000-8000-000000000004"
	notificationCourseID      = "a5000000-0000-4000-8000-000000000005"
	notificationUserID        = "a6000000-0000-4000-8000-000000000006"
	notificationSecretID      = "a8000000-0000-4000-8000-000000000008"
	notificationToken         = "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE"
)

func TestHandlerSendsProtectedEnrollmentSetupNotification(t *testing.T) {
	academyReader, identityService, sender, event := notificationFixtures(t)
	handler, err := NewHandler(academyReader, identityService, sender)
	if err != nil {
		t.Fatalf("NewHandler() error = %v", err)
	}
	if err := handler.Handle(context.Background(), event); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if sender.readyCalls != 1 || sender.sendCalls != 1 || identityService.issueCalls != 1 ||
		identityService.revokeCalls != 0 {
		t.Fatalf("ready/send/issue/revoke calls = %d/%d/%d/%d", sender.readyCalls, sender.sendCalls, identityService.issueCalls, identityService.revokeCalls)
	}
	message := sender.message
	if message.CorrelationID != event.ID || message.IdempotencyKey == event.ID ||
		message.Template != EnrollmentTemplate ||
		message.Recipient != identityService.user.Email || message.Action == nil ||
		message.Action.Kind != PasswordSetupAction ||
		message.Action.Secret.Encoded() != notificationToken ||
		message.Parameters["course_name"] != academyReader.course.Name ||
		message.Parameters["cohort_name"] != academyReader.cohort.Name {
		t.Fatalf("sent message = %+v", message)
	}
}

func TestHandlerSendsConfirmationWithoutSetupForExistingCredential(t *testing.T) {
	academyReader, identityService, sender, event := notificationFixtures(t)
	identityService.delivery = nil
	handler, err := NewHandler(academyReader, identityService, sender)
	if err != nil {
		t.Fatalf("NewHandler() error = %v", err)
	}
	if err := handler.Handle(context.Background(), event); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if sender.message.Action != nil || sender.message.Recipient != identityService.user.Email ||
		sender.message.IdempotencyKey == event.ID || identityService.revokeCalls != 0 {
		t.Fatalf("existing-credential message = %+v", sender.message)
	}
}

func TestHandlerChecksReadinessBeforeIssuingSecret(t *testing.T) {
	academyReader, identityService, sender, event := notificationFixtures(t)
	sender.readyErr = errors.New("provider offline")
	handler, _ := NewHandler(academyReader, identityService, sender)
	err := handler.Handle(context.Background(), event)
	if !errors.Is(err, notification.ErrDeliveryUnavailable) ||
		identityService.issueCalls != 0 || sender.sendCalls != 0 {
		t.Fatalf("Handle() error/issue/send = %v/%d/%d", err, identityService.issueCalls, sender.sendCalls)
	}
}

func TestHandlerRevokesSetupSecretWhenDeliveryFails(t *testing.T) {
	academyReader, identityService, sender, event := notificationFixtures(t)
	sender.sendErr = errors.New("provider timeout")
	handler, _ := NewHandler(academyReader, identityService, sender)
	err := handler.Handle(context.Background(), event)
	if !errors.Is(err, notification.ErrDeliveryUnavailable) || identityService.revokeCalls != 1 ||
		identityService.revocationReason != deliveryFailureReason {
		t.Fatalf("Handle() error/revocation = %v/%d/%q", err, identityService.revokeCalls, identityService.revocationReason)
	}
}

func TestHandlerRejectsUnverifiedIdentityAndInconsistentEvents(t *testing.T) {
	academyReader, identityService, sender, event := notificationFixtures(t)
	identityService.user.EmailVerifiedAt = nil
	handler, _ := NewHandler(academyReader, identityService, sender)
	if err := handler.Handle(context.Background(), event); !errors.Is(err, ErrEnrollmentNotificationConflict) {
		t.Fatalf("unverified Handle() error = %v", err)
	}
	if identityService.issueCalls != 0 {
		t.Fatalf("unverified identity setup issues = %d", identityService.issueCalls)
	}

	_, identityService, sender, event = notificationFixtures(t)
	academyReader, _, _, _ = notificationFixtures(t)
	academyReader.enrollment.CourseID = "b5000000-0000-4000-8000-000000000005"
	handler, _ = NewHandler(academyReader, identityService, sender)
	if err := handler.Handle(context.Background(), event); !errors.Is(err, ErrEnrollmentNotificationConflict) {
		t.Fatalf("inconsistent Handle() error = %v", err)
	}
}

func TestDecodeEnrollmentActivatedRejectsMalformedContracts(t *testing.T) {
	_, _, _, valid := notificationFixtures(t)
	tests := []struct {
		name   string
		mutate func(*outbox.StoredEvent)
	}{
		{name: "type", mutate: func(event *outbox.StoredEvent) { event.Type = "academy.enrollment.created.v1" }},
		{name: "version", mutate: func(event *outbox.StoredEvent) { event.Version = 2 }},
		{name: "source", mutate: func(event *outbox.StoredEvent) { event.Source = "academy" }},
		{name: "subject", mutate: func(event *outbox.StoredEvent) { event.Subject = notificationApplicationID }},
		{name: "unknown field", mutate: func(event *outbox.StoredEvent) {
			event.Payload = append(event.Payload[:len(event.Payload)-1], []byte(`,"email":"private@example.com"}`)...)
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			event := valid
			event.Payload = append([]byte(nil), valid.Payload...)
			test.mutate(&event)
			if _, err := decodeEnrollmentActivated(event); !errors.Is(err, ErrInvalidEnrollmentActivatedEvent) {
				t.Fatalf("decodeEnrollmentActivated() error = %v", err)
			}
		})
	}
}

type notificationAcademyStub struct {
	enrollment academy.Enrollment
	course     academy.Course
	cohort     academy.Cohort
}

func (stub *notificationAcademyStub) FindEnrollment(context.Context, academy.EnrollmentID) (academy.Enrollment, error) {
	return stub.enrollment, nil
}

func (stub *notificationAcademyStub) FindCourse(context.Context, academy.CourseID) (academy.Course, error) {
	return stub.course, nil
}

func (stub *notificationAcademyStub) FindCohort(context.Context, academy.CohortID) (academy.Cohort, error) {
	return stub.cohort, nil
}

type notificationIdentityStub struct {
	user             identity.User
	delivery         *identity.PasswordSetupDelivery
	issueCalls       int
	revokeCalls      int
	revocationReason string
}

func (stub *notificationIdentityStub) FindUser(context.Context, identity.UserID) (identity.User, error) {
	return stub.user, nil
}

func (stub *notificationIdentityStub) IssuePasswordSetup(context.Context, string) (*identity.PasswordSetupDelivery, error) {
	stub.issueCalls++
	return stub.delivery, nil
}

func (stub *notificationIdentityStub) RevokePasswordSetup(_ context.Context, _ identity.PasswordSetupDelivery, reason string) error {
	stub.revokeCalls++
	stub.revocationReason = reason
	return nil
}

type notificationSenderStub struct {
	readyCalls int
	sendCalls  int
	readyErr   error
	sendErr    error
	message    notification.Message
}

func (stub *notificationSenderStub) Ready(context.Context) error {
	stub.readyCalls++
	return stub.readyErr
}

func (stub *notificationSenderStub) Send(_ context.Context, message notification.Message) error {
	stub.sendCalls++
	stub.message = message
	return stub.sendErr
}

func notificationFixtures(t *testing.T) (*notificationAcademyStub, *notificationIdentityStub, *notificationSenderStub, outbox.StoredEvent) {
	t.Helper()
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	activatedAt := now
	verifiedAt := now.Add(-time.Hour)
	token, err := identity.NewOneTimeSecretToken(notificationToken)
	if err != nil {
		t.Fatalf("NewOneTimeSecretToken() error = %v", err)
	}
	payload, err := json.Marshal(enrollmentActivatedPayload{
		Operation: "enrollment_activated", ApplicationID: notificationApplicationID,
		EnrollmentID: notificationEnrollmentID, BillingEventID: notificationBillingID,
		CohortID: notificationCohortID, CourseID: notificationCourseID,
		UserID: notificationUserID, Status: "active",
	})
	if err != nil {
		t.Fatalf("marshal event payload: %v", err)
	}
	academyReader := &notificationAcademyStub{
		enrollment: academy.Enrollment{
			ID: notificationEnrollmentID, ApplicationID: notificationApplicationID,
			CohortID: notificationCohortID, CourseID: notificationCourseID,
			UserID: notificationUserID, Status: academy.EnrollmentStatusActive,
			StatusChangedAt: now, ActivatedAt: &activatedAt,
			CreatedAt: now.Add(-time.Minute), UpdatedAt: now,
		},
		course: academy.Course{
			ID: notificationCourseID, CohortID: notificationCohortID,
			Code: "devops", Name: "DevOps Engineering",
		},
		cohort: academy.Cohort{
			ID: notificationCohortID, Code: "cohort-two", Name: "Cohort Two",
			StartsAt: now.Add(7 * 24 * time.Hour),
		},
	}
	identityService := &notificationIdentityStub{
		user: identity.User{
			ID: notificationUserID, Email: "student@example.com",
			NormalizedEmail: "student@example.com", Status: identity.UserStatusActive,
			EmailVerifiedAt: &verifiedAt,
		},
		delivery: &identity.PasswordSetupDelivery{
			SecretID: notificationSecretID, UserID: notificationUserID,
			Email: "student@example.com", ExpiresAt: now.Add(30 * time.Minute),
			Token: token,
		},
	}
	event := outbox.StoredEvent{
		ID: notificationEventID,
		Event: outbox.Event{
			Type:    academy.AcademyEnrollmentActivatedEventType,
			Version: 1, Source: "kybern-api/academy", Subject: notificationEnrollmentID,
			Payload: payload, OccurredAt: now,
		},
	}
	return academyReader, identityService, &notificationSenderStub{}, event
}
