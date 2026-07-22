package identity

import (
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	ErrRepositoryUnavailable          = errors.New("identity repository requires a database")
	ErrRepositoryFailure              = errors.New("identity repository operation failed")
	ErrUserNotFound                   = errors.New("identity user not found")
	ErrCredentialNotFound             = errors.New("identity credential not found")
	ErrUserAlreadyExists              = errors.New("identity user already exists")
	ErrCredentialAlreadyExists        = errors.New("identity credential already exists")
	ErrEmailAlreadyExists             = errors.New("identity email already exists")
	ErrActivePasswordCredentialExists = errors.New("active password credential already exists")
	ErrConcurrentRepositoryUpdate     = errors.New("identity record changed or no longer exists")
)

func validateRepositoryUpdate(
	updatedAt time.Time,
	expectedUpdatedAt time.Time,
) error {
	if expectedUpdatedAt.IsZero() {
		return invalidField("expected_updated_at", "is required")
	}
	if !updatedAt.After(expectedUpdatedAt) {
		return invalidField("updated_at", "must follow expected_updated_at")
	}
	return nil
}

func mapUserWriteError(operation string, err error) error {
	if err == nil {
		return nil
	}

	var pgError *pgconn.PgError
	if errors.As(err, &pgError) && pgError.Code == "23505" {
		switch pgError.ConstraintName {
		case "users_pkey":
			return fmt.Errorf("%s: %w", operation, ErrUserAlreadyExists)
		case "users_normalized_email_key":
			return fmt.Errorf("%s: %w", operation, ErrEmailAlreadyExists)
		}
	}
	if errors.As(err, &pgError) {
		return sanitizedPostgreSQLError(operation, pgError)
	}
	return fmt.Errorf("%s: %w", operation, err)
}

func mapCredentialWriteError(operation string, err error) error {
	if err == nil {
		return nil
	}

	var pgError *pgconn.PgError
	if errors.As(err, &pgError) {
		switch {
		case pgError.Code == "23505" && pgError.ConstraintName == "credentials_pkey":
			return fmt.Errorf("%s: %w", operation, ErrCredentialAlreadyExists)
		case pgError.Code == "23505" &&
			pgError.ConstraintName == "uq_credentials_active_password_per_user":
			return fmt.Errorf(
				"%s: %w",
				operation,
				ErrActivePasswordCredentialExists,
			)
		case pgError.Code == "23503" &&
			pgError.ConstraintName == "credentials_user_fk":
			return fmt.Errorf("%s: %w", operation, ErrUserNotFound)
		}
		return sanitizedPostgreSQLError(operation, pgError)
	}
	return fmt.Errorf("%s: %w", operation, err)
}

func sanitizedPostgreSQLError(
	operation string,
	err *pgconn.PgError,
) error {
	return fmt.Errorf(
		"%s: %w (PostgreSQL code %s)",
		operation,
		ErrRepositoryFailure,
		err.Code,
	)
}

func scanUser(row pgx.Row) (User, error) {
	var (
		id     string
		status string
		user   User
	)
	if err := row.Scan(
		&id,
		&user.Email,
		&user.NormalizedEmail,
		&status,
		&user.StatusChangedAt,
		&user.EmailVerifiedAt,
		&user.CreatedAt,
		&user.UpdatedAt,
	); err != nil {
		return User{}, err
	}

	user.ID = UserID(id)
	user.Status = UserStatus(status)
	if err := user.Validate(); err != nil {
		return User{}, fmt.Errorf("decode identity user: %w", err)
	}
	return user, nil
}

func scanCredential(row pgx.Row) (Credential, error) {
	var (
		id                string
		userID            string
		kind              string
		passwordAlgorithm string
		passwordHash      string
		status            string
		credential        Credential
	)
	if err := row.Scan(
		&id,
		&userID,
		&kind,
		&passwordAlgorithm,
		&passwordHash,
		&status,
		&credential.MustChangeAtNextLogin,
		&credential.LastVerifiedAt,
		&credential.RevokedAt,
		&credential.CreatedAt,
		&credential.UpdatedAt,
	); err != nil {
		return Credential{}, err
	}

	hash, err := NewPasswordHash(passwordHash)
	if err != nil {
		return Credential{}, fmt.Errorf("decode identity credential: %w", err)
	}
	credential.ID = CredentialID(id)
	credential.UserID = UserID(userID)
	credential.Kind = CredentialKind(kind)
	credential.PasswordAlgorithm = PasswordAlgorithm(passwordAlgorithm)
	credential.PasswordHash = hash
	credential.Status = CredentialStatus(status)
	if err := credential.Validate(); err != nil {
		return Credential{}, fmt.Errorf("decode identity credential: %w", err)
	}
	return credential, nil
}
