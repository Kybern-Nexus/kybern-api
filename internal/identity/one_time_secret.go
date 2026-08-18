package identity

import (
	"time"
)

type OneTimeSecretPurpose string

const (
	OneTimeSecretPurposeInvitation        OneTimeSecretPurpose = "invitation"
	OneTimeSecretPurposePasswordReset     OneTimeSecretPurpose = "password_reset"
	OneTimeSecretPurposePasswordSetup     OneTimeSecretPurpose = "password_setup"
	OneTimeSecretPurposeEmailVerification OneTimeSecretPurpose = "email_verification"
)

type OneTimeSecretStatus string

const (
	OneTimeSecretStatusActive   OneTimeSecretStatus = "active"
	OneTimeSecretStatusConsumed OneTimeSecretStatus = "consumed"
	OneTimeSecretStatusRevoked  OneTimeSecretStatus = "revoked"
)

type OneTimeSecret struct {
	ID               OneTimeSecretID
	UserID           UserID
	Purpose          OneTimeSecretPurpose
	Digest           SecretDigest
	Status           OneTimeSecretStatus
	ConsumedAt       *time.Time
	RevokedAt        *time.Time
	RevocationReason string
	ExpiresAt        time.Time
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

type Invitation struct {
	OneTimeSecretID OneTimeSecretID
	RoleID          RoleID
	InvitedBy       UserID
	CreatedAt       time.Time
}

func (invitation Invitation) Validate() error {
	if err := validateOneTimeSecretID(invitation.OneTimeSecretID); err != nil {
		return err
	}
	if err := validateRoleID(invitation.RoleID); err != nil {
		return err
	}
	if err := validateUserID(invitation.InvitedBy); err != nil {
		return err
	}
	return validateTime("created_at", invitation.CreatedAt)
}

func (secret OneTimeSecret) Validate() error {
	if err := validateOneTimeSecretID(secret.ID); err != nil {
		return err
	}
	if err := validateUserID(secret.UserID); err != nil {
		return err
	}
	if !secret.Purpose.valid() {
		return invalidField("one_time_secret_purpose", "is unsupported")
	}
	if secret.Digest.empty() {
		return invalidField("secret_digest", "is required")
	}
	if !secret.Status.valid() {
		return invalidField("one_time_secret_status", "is unsupported")
	}
	if err := validateTimeline(secret.CreatedAt, secret.UpdatedAt); err != nil {
		return err
	}
	if !secret.ExpiresAt.After(secret.CreatedAt) {
		return invalidField("expires_at", "must follow created_at")
	}

	switch secret.Status {
	case OneTimeSecretStatusActive:
		if secret.ConsumedAt != nil || secret.RevokedAt != nil ||
			secret.RevocationReason != "" {
			return invalidField(
				"one_time_secret_status",
				"conflicts with terminal fields",
			)
		}
	case OneTimeSecretStatusConsumed:
		if secret.ConsumedAt == nil {
			return invalidField("consumed_at", "is required when consumed")
		}
		if secret.ConsumedAt.Before(secret.CreatedAt) ||
			secret.ConsumedAt.After(secret.UpdatedAt) {
			return invalidField("consumed_at", "must be within the model timeline")
		}
		if !secret.ConsumedAt.Before(secret.ExpiresAt) {
			return invalidField("consumed_at", "must precede expires_at")
		}
		if secret.RevokedAt != nil || secret.RevocationReason != "" {
			return invalidField(
				"one_time_secret_status",
				"conflicts with revocation fields",
			)
		}
	case OneTimeSecretStatusRevoked:
		if secret.RevokedAt == nil {
			return invalidField("revoked_at", "is required when revoked")
		}
		if secret.RevokedAt.Before(secret.CreatedAt) ||
			secret.RevokedAt.After(secret.UpdatedAt) {
			return invalidField("revoked_at", "must be within the model timeline")
		}
		if err := validateReason(
			"revocation_reason",
			secret.RevocationReason,
		); err != nil {
			return err
		}
		if secret.ConsumedAt != nil {
			return invalidField(
				"one_time_secret_status",
				"conflicts with consumed_at",
			)
		}
	}
	return nil
}

func (purpose OneTimeSecretPurpose) valid() bool {
	switch purpose {
	case OneTimeSecretPurposeInvitation,
		OneTimeSecretPurposePasswordReset,
		OneTimeSecretPurposePasswordSetup,
		OneTimeSecretPurposeEmailVerification:
		return true
	default:
		return false
	}
}

func (status OneTimeSecretStatus) valid() bool {
	switch status {
	case OneTimeSecretStatusActive,
		OneTimeSecretStatusConsumed,
		OneTimeSecretStatusRevoked:
		return true
	default:
		return false
	}
}

func (secret OneTimeSecret) UsableAt(at time.Time) bool {
	return secret.Status == OneTimeSecretStatusActive &&
		!at.IsZero() &&
		!at.Before(secret.CreatedAt) &&
		at.Before(secret.ExpiresAt)
}
