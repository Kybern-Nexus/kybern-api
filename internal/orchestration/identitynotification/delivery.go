// Package identitynotification maps Identity one-time actions to the Platform
// notification port. Neither Identity nor the gateway depends on Resend.
package identitynotification

import (
	"context"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/notification"
	"github.com/google/uuid"
)

type Delivery struct{ sender notification.Sender }

func New(sender notification.Sender) (*Delivery, error) {
	if sender == nil {
		return nil, notification.ErrDeliveryUnavailable
	}
	return &Delivery{sender: sender}, nil
}
func (d *Delivery) Ready(ctx context.Context) error {
	if d == nil || d.sender == nil {
		return notification.ErrDeliveryUnavailable
	}
	if d.sender.Ready(ctx) != nil {
		return notification.ErrDeliveryUnavailable
	}
	return nil
}
func (d *Delivery) send(ctx context.Context, user identity.UserID, email, kind string, token identity.OneTimeSecretToken, expires time.Time, parameters ...map[string]string) error {
	if d.Ready(ctx) != nil {
		return notification.ErrDeliveryUnavailable
	}
	secret, err := notification.NewOneTimeSecret(token.Encoded())
	if err != nil {
		return notification.ErrInvalidMessage
	}
	// A fresh action has a fresh key; retry of the same action stays stable.
	// Neither the key nor correlation contains the raw secret or email address.
	digest, err := token.Digest()
	if err != nil {
		return notification.ErrInvalidMessage
	}
	material := append([]byte(kind+"\x00"), digest.Bytes()...)
	defer clear(material)
	id := uuid.NewSHA1(uuid.NameSpaceOID, material).String()
	message := notification.Message{CorrelationID: string(user), IdempotencyKey: id, Template: kind, Recipient: email, Action: &notification.OneTimeAction{Kind: kind, Secret: secret, ExpiresAt: expires}}
	if len(parameters) > 0 {
		message.Parameters = parameters[0]
	}
	if message.Validate() != nil {
		return notification.ErrInvalidMessage
	}
	if err := d.sender.Send(ctx, message); err != nil {
		return notification.ErrDeliveryUnavailable
	}
	return nil
}
func (d *Delivery) DeliverInvitation(ctx context.Context, v identity.CreatedInvitation) error {
	kind, audience := "identity.invitation.v1", ""
	switch v.Role.Key {
	case identity.PrivilegedRoleAdministrator:
		audience = "admin"
	case identity.PrivilegedRoleInstructor:
		audience = "academy"
	case identity.PrivilegedRoleWorkforceMember:
		kind, audience = "workforce.invitation.v1", "admin"
	case "": // Compatibility with delivery-only callers; gateway invitations carry a role.
	default:
		return notification.ErrInvalidMessage
	}
	parameters := map[string]string{}
	if audience != "" {
		parameters["audience"] = audience
	}
	return d.send(ctx, v.User.ID, v.User.Email, kind, v.Token, v.Secret.ExpiresAt, parameters)
}
func (d *Delivery) DeliverPasswordReset(ctx context.Context, v identity.PasswordResetDelivery) error {
	return d.send(ctx, v.UserID, v.Email, "identity.password_reset.v1", v.Token, v.ExpiresAt)
}
func (d *Delivery) DeliverEmailVerification(ctx context.Context, v identity.EmailVerificationDelivery) error {
	return d.send(ctx, v.UserID, v.Email, "identity.email_verification.v1", v.Token, v.ExpiresAt)
}
func (d *Delivery) DeliverPasswordSetup(ctx context.Context, v identity.PasswordSetupDelivery) error {
	return d.send(ctx, v.UserID, v.Email, "identity.password_setup.v1", v.Token, v.ExpiresAt)
}

// DeliverApplicantAccess sends the one-time link that establishes the
// application-only browser session. It is deliberately a distinct template
// from ordinary email verification: the link returns to the Academy
// application journey and can safely confirm either a first-time email
// verification or a returning applicant-access token.
func (d *Delivery) DeliverApplicantAccess(ctx context.Context, v identity.ApplicantAccessDelivery) error {
	return d.send(ctx, v.UserID, v.Email, "academy.applicant_access.v1", v.Token, v.ExpiresAt)
}
