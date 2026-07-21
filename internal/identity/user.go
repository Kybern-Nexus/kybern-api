package identity

import (
	"net/mail"
	"strings"
	"time"
)

const maxEmailLength = 254

type UserStatus string

const (
	UserStatusPending     UserStatus = "pending"
	UserStatusActive      UserStatus = "active"
	UserStatusSuspended   UserStatus = "suspended"
	UserStatusDeactivated UserStatus = "deactivated"
)

type User struct {
	ID              UserID
	Email           string
	NormalizedEmail string
	Status          UserStatus
	StatusChangedAt time.Time
	EmailVerifiedAt *time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

func NewUser(id UserID, email string, createdAt time.Time) (User, error) {
	normalizedEmail, err := NormalizeEmail(email)
	if err != nil {
		return User{}, err
	}

	user := User{
		ID:              id,
		Email:           strings.TrimSpace(email),
		NormalizedEmail: normalizedEmail,
		Status:          UserStatusPending,
		StatusChangedAt: createdAt,
		CreatedAt:       createdAt,
		UpdatedAt:       createdAt,
	}
	if err := user.Validate(); err != nil {
		return User{}, err
	}
	return user, nil
}

func NormalizeEmail(value string) (string, error) {
	candidate := strings.TrimSpace(value)
	if candidate == "" {
		return "", invalidField("email", "is required")
	}
	if len(candidate) > maxEmailLength {
		return "", invalidField("email", "is too long")
	}
	address, err := mail.ParseAddress(candidate)
	if err != nil || address.Address != candidate {
		return "", invalidField("email", "must be a bare valid address")
	}
	return strings.ToLower(candidate), nil
}

func (user User) Validate() error {
	if err := validateUserID(user.ID); err != nil {
		return err
	}
	normalizedEmail, err := NormalizeEmail(user.Email)
	if err != nil {
		return err
	}
	if user.NormalizedEmail != normalizedEmail {
		return invalidField("normalized_email", "does not match email")
	}
	if !user.Status.valid() {
		return invalidField("status", "is unsupported")
	}
	if err := validateTimeline(user.CreatedAt, user.UpdatedAt); err != nil {
		return err
	}
	if user.StatusChangedAt.Before(user.CreatedAt) ||
		user.StatusChangedAt.After(user.UpdatedAt) {
		return invalidField(
			"status_changed_at",
			"must be within the model timeline",
		)
	}
	if user.EmailVerifiedAt != nil &&
		(user.EmailVerifiedAt.Before(user.CreatedAt) ||
			user.EmailVerifiedAt.After(user.UpdatedAt)) {
		return invalidField(
			"email_verified_at",
			"must be within the model timeline",
		)
	}
	return nil
}

func (status UserStatus) valid() bool {
	switch status {
	case UserStatusPending,
		UserStatusActive,
		UserStatusSuspended,
		UserStatusDeactivated:
		return true
	default:
		return false
	}
}

func (user User) CanAuthenticate() bool {
	return user.Status == UserStatusActive
}
