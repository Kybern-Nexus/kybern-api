package notification_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/notification"
)

const notificationTestToken = "AQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQEBAQE"

func TestOneTimeSecretRequiresExplicitAccessAndCannotSerialize(t *testing.T) {
	secret, err := notification.NewOneTimeSecret(notificationTestToken)
	if err != nil {
		t.Fatalf("NewOneTimeSecret() error = %v", err)
	}
	if secret.Encoded() != notificationTestToken || secret.Fingerprint() == "" {
		t.Fatal("secret explicit access or fingerprint is unavailable")
	}
	if rendered := fmt.Sprintf("%v/%s/%q", secret, secret, secret); rendered != "[REDACTED]/[REDACTED]/[REDACTED]" {
		t.Fatalf("formatted secret = %q", rendered)
	}
	if _, err := json.Marshal(secret); !errors.Is(err, notification.ErrSensitiveValue) {
		t.Fatalf("MarshalJSON() error = %v", err)
	}
}

func TestMessageValidation(t *testing.T) {
	secret, err := notification.NewOneTimeSecret(notificationTestToken)
	if err != nil {
		t.Fatalf("NewOneTimeSecret() error = %v", err)
	}
	valid := notification.Message{
		CorrelationID:  "a6000000-0000-4000-8000-000000000006",
		IdempotencyKey: "a7000000-0000-4000-8000-000000000007",
		Template:       "academy.enrollment.confirmed.v1",
		Recipient:      "student@example.com",
		Parameters: map[string]string{
			"course_name": "DevOps Engineering",
			"cohort_name": "Cohort Two",
		},
		Action: &notification.OneTimeAction{
			Kind: "identity.password_setup.v1", Secret: secret,
			ExpiresAt: time.Now().UTC().Add(time.Hour),
		},
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid Message.Validate() error = %v", err)
	}

	tests := []struct {
		name   string
		mutate func(*notification.Message)
	}{
		{name: "correlation ID", mutate: func(message *notification.Message) { message.CorrelationID = "event" }},
		{name: "event ID", mutate: func(message *notification.Message) { message.IdempotencyKey = "event" }},
		{name: "template", mutate: func(message *notification.Message) { message.Template = "enrollment" }},
		{name: "recipient", mutate: func(message *notification.Message) { message.Recipient = "Student <student@example.com>" }},
		{name: "parameter key", mutate: func(message *notification.Message) { message.Parameters = map[string]string{"CourseName": "DevOps"} }},
		{name: "parameter value", mutate: func(message *notification.Message) { message.Parameters = map[string]string{"course_name": " "} }},
		{name: "action kind", mutate: func(message *notification.Message) { message.Action.Kind = "setup" }},
		{name: "action secret", mutate: func(message *notification.Message) { message.Action.Secret = notification.OneTimeSecret{} }},
		{name: "action expiry", mutate: func(message *notification.Message) { message.Action.ExpiresAt = time.Time{} }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			candidate := valid
			candidate.Parameters = map[string]string{"course_name": "DevOps Engineering"}
			action := *valid.Action
			candidate.Action = &action
			test.mutate(&candidate)
			if err := candidate.Validate(); !errors.Is(err, notification.ErrInvalidMessage) {
				t.Fatalf("Message.Validate() error = %v", err)
			}
		})
	}
}
