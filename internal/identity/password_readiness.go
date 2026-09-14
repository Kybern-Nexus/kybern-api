package identity

import (
	"context"
	"errors"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/jackc/pgx/v5"
)

// PasswordReadiness is a current account-state observation, not an authorization
// decision or proof that a password/email delivery works. It exposes no secrets.
type PasswordReadiness string

const (
	PasswordReadinessSuspended            PasswordReadiness = "suspended"
	PasswordReadinessDeactivated          PasswordReadiness = "deactivated"
	PasswordReadinessVerificationRequired PasswordReadiness = "verification_required"
	PasswordReadinessSetupRequired        PasswordReadiness = "password_setup_required"
	PasswordReadinessChangeRequired       PasswordReadiness = "password_change_required"
	PasswordReadinessCredentialPresent    PasswordReadiness = "credential_present"
	PasswordReadinessManualReview         PasswordReadiness = "manual_review_required"
)

// InspectPasswordReadiness reads current user state and only active credential
// metadata. It neither loads the current password hash nor performs a KDF.
// Call inside a read-only repeatable-read transaction for a consistent audit.
func InspectPasswordReadiness(ctx context.Context, tx database.Transaction, id UserID) (PasswordReadiness, error) {
	if tx == nil {
		return "", ErrRepositoryUnavailable
	}
	user, err := NewUserRepository(tx).FindByID(ctx, id)
	if err != nil {
		return "", err
	}
	if state := passwordAccountReadiness(user); state != "" {
		return state, nil
	}
	var mustChange bool
	err = tx.QueryRow(ctx, `SELECT must_change_at_next_login FROM auth.credentials WHERE user_id=$1::uuid AND kind='password' AND status='active'`, id).Scan(&mustChange)
	if errors.Is(err, pgx.ErrNoRows) {
		return PasswordReadinessSetupRequired, nil
	}
	if err != nil {
		return "", ErrRepositoryUnavailable
	}
	if mustChange {
		return PasswordReadinessChangeRequired, nil
	}
	return PasswordReadinessCredentialPresent, nil
}

func passwordAccountReadiness(user User) PasswordReadiness {
	switch user.Status {
	case UserStatusSuspended:
		return PasswordReadinessSuspended
	case UserStatusDeactivated:
		return PasswordReadinessDeactivated
	case UserStatusPending:
		if user.EmailVerifiedAt == nil {
			return PasswordReadinessVerificationRequired
		}
		return PasswordReadinessManualReview
	case UserStatusActive:
		if user.EmailVerifiedAt == nil {
			return PasswordReadinessVerificationRequired
		}
		return ""
	default:
		return PasswordReadinessManualReview
	}
}
