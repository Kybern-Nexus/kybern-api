package identitynotification

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/notification"
	"github.com/google/uuid"
)

type captureSender struct {
	messages              []notification.Message
	readyError, sendError error
}

func (s *captureSender) Ready(context.Context) error { return s.readyError }
func (s *captureSender) Send(_ context.Context, m notification.Message) error {
	s.messages = append(s.messages, m)
	return s.sendError
}

func TestDeliveryMappingAndSanitization(t *testing.T) {
	s := &captureSender{}
	d, err := New(s)
	if err != nil {
		t.Fatal(err)
	}
	u := identity.UserID(uuid.NewString())
	email := "user@example.test"
	expiry := time.Now().Add(time.Hour)
	token, err := identity.NewOneTimeSecretToken(base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("a", 32))))
	if err != nil {
		t.Fatal(err)
	}
	for _, send := range []func() error{
		func() error {
			return d.DeliverInvitation(t.Context(), identity.CreatedInvitation{User: identity.User{ID: u, Email: email}, Token: token, Secret: identity.OneTimeSecret{ExpiresAt: expiry}})
		},
		func() error {
			return d.DeliverPasswordReset(t.Context(), identity.PasswordResetDelivery{UserID: u, Email: email, Token: token, ExpiresAt: expiry})
		},
		func() error {
			return d.DeliverEmailVerification(t.Context(), identity.EmailVerificationDelivery{UserID: u, Email: email, Token: token, ExpiresAt: expiry})
		},
		func() error {
			return d.DeliverPasswordSetup(t.Context(), identity.PasswordSetupDelivery{UserID: u, Email: email, Token: token, ExpiresAt: expiry})
		},
		func() error {
			return d.DeliverApplicantAccess(t.Context(), identity.ApplicantAccessDelivery{UserID: u, Email: email, Token: token, ExpiresAt: expiry})
		},
	} {
		if err := send(); err != nil {
			t.Fatal(err)
		}
		if err := send(); err != nil {
			t.Fatal(err)
		}
	}
	keys := map[string]bool{}
	for i := 0; i < len(s.messages); i += 2 {
		m := s.messages[i]
		if m.Validate() != nil || m.Recipient != email || m.CorrelationID != string(u) || m.Action.Secret.Encoded() != token.Encoded() || !m.Action.ExpiresAt.Equal(expiry) {
			t.Fatal("incorrect Identity mapping")
		}
		if m.IdempotencyKey != s.messages[i+1].IdempotencyKey || keys[m.IdempotencyKey] {
			t.Fatal("unstable or colliding action key")
		}
		keys[m.IdempotencyKey] = true
	}
	next, _ := identity.NewOneTimeSecretToken(base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("b", 32))))
	if err := d.DeliverPasswordSetup(t.Context(), identity.PasswordSetupDelivery{UserID: u, Email: email, Token: next, ExpiresAt: expiry}); err != nil {
		t.Fatal(err)
	}
	if keys[s.messages[len(s.messages)-1].IdempotencyKey] {
		t.Fatal("new secret reused action key")
	}
	s.sendError = errors.New("private-provider-response")
	if d.DeliverPasswordSetup(t.Context(), identity.PasswordSetupDelivery{UserID: u, Email: email, Token: token, ExpiresAt: expiry}) != notification.ErrDeliveryUnavailable {
		t.Fatal("leaked provider send error")
	}
	s.readyError = s.sendError
	if d.Ready(t.Context()) != notification.ErrDeliveryUnavailable {
		t.Fatal("leaked readiness error")
	}
	if _, err := New(nil); err == nil {
		t.Fatal("accepted nil sender")
	}
}

func TestInvitationAudienceMapping(t *testing.T) {
	sender := &captureSender{}
	delivery, _ := New(sender)
	token, _ := identity.NewOneTimeSecretToken(base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("b", 32))))
	for _, tc := range []struct{ role, template, audience string }{
		{identity.PrivilegedRoleAdministrator, "identity.invitation.v1", "admin"},
		{identity.PrivilegedRoleInstructor, "identity.invitation.v1", "academy"},
		{identity.PrivilegedRoleWorkforceMember, "workforce.invitation.v1", "admin"},
	} {
		err := delivery.DeliverInvitation(t.Context(), identity.CreatedInvitation{User: identity.User{ID: identity.UserID(uuid.NewString()), Email: "recipient@example.test"}, Role: identity.Role{Key: tc.role}, Token: token, Secret: identity.OneTimeSecret{ExpiresAt: time.Now().Add(time.Hour)}})
		if err != nil {
			t.Fatal(err)
		}
		message := sender.messages[len(sender.messages)-1]
		if message.Template != tc.template || message.Parameters["audience"] != tc.audience {
			t.Error("wrong invitation audience")
		}
	}
}
