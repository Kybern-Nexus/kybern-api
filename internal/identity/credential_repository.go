package identity

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/jackc/pgx/v5"
)

const credentialProjection = `
    id::text,
    user_id::text,
    kind,
    password_algorithm,
    password_hash,
    status,
    must_change_at_next_login,
    last_verified_at,
    revoked_at,
    created_at,
    updated_at`

type CredentialRepository struct {
	db database.DBTX
}

func NewCredentialRepository(db database.DBTX) *CredentialRepository {
	return &CredentialRepository{db: db}
}

func (repository *CredentialRepository) Create(
	ctx context.Context,
	credential Credential,
) (Credential, error) {
	if repository == nil || repository.db == nil {
		return Credential{}, ErrRepositoryUnavailable
	}
	if err := credential.Validate(); err != nil {
		return Credential{}, err
	}

	stored, err := scanCredential(repository.db.QueryRow(
		ctx,
		`INSERT INTO auth.credentials (
		    id,
		    user_id,
		    kind,
		    password_algorithm,
		    password_hash,
		    status,
		    must_change_at_next_login,
		    last_verified_at,
		    revoked_at,
		    created_at,
		    updated_at
		 ) VALUES (
		    $1::uuid,
		    $2::uuid,
		    $3,
		    $4,
		    $5,
		    $6,
		    $7,
		    $8,
		    $9,
		    $10,
		    $11
		 )
		 RETURNING `+credentialProjection,
		credential.ID,
		credential.UserID,
		credential.Kind,
		credential.PasswordAlgorithm,
		credential.PasswordHash.Encoded(),
		credential.Status,
		credential.MustChangeAtNextLogin,
		credential.LastVerifiedAt,
		credential.RevokedAt,
		credential.CreatedAt,
		credential.UpdatedAt,
	))
	if err != nil {
		return Credential{}, mapCredentialWriteError(
			"create identity credential",
			err,
		)
	}
	return stored, nil
}

func (repository *CredentialRepository) FindByID(
	ctx context.Context,
	id CredentialID,
) (Credential, error) {
	if repository == nil || repository.db == nil {
		return Credential{}, ErrRepositoryUnavailable
	}
	if err := validateCredentialID(id); err != nil {
		return Credential{}, err
	}

	credential, err := scanCredential(repository.db.QueryRow(
		ctx,
		`SELECT `+credentialProjection+`
		 FROM auth.credentials
		 WHERE id = $1::uuid`,
		id,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return Credential{}, ErrCredentialNotFound
	}
	if err != nil {
		return Credential{}, fmt.Errorf("find identity credential by ID: %w", err)
	}
	return credential, nil
}

func (repository *CredentialRepository) FindActivePasswordByUserID(
	ctx context.Context,
	userID UserID,
) (Credential, error) {
	if repository == nil || repository.db == nil {
		return Credential{}, ErrRepositoryUnavailable
	}
	if err := validateUserID(userID); err != nil {
		return Credential{}, err
	}

	credential, err := scanCredential(repository.db.QueryRow(
		ctx,
		`SELECT `+credentialProjection+`
		 FROM auth.credentials
		 WHERE user_id = $1::uuid
		   AND kind = 'password'
		   AND status = 'active'`,
		userID,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return Credential{}, ErrCredentialNotFound
	}
	if err != nil {
		return Credential{}, fmt.Errorf(
			"find active password credential by user ID: %w",
			err,
		)
	}
	return credential, nil
}

func (repository *CredentialRepository) Update(
	ctx context.Context,
	credential Credential,
	expectedUpdatedAt time.Time,
) (Credential, error) {
	if repository == nil || repository.db == nil {
		return Credential{}, ErrRepositoryUnavailable
	}
	if err := credential.Validate(); err != nil {
		return Credential{}, err
	}
	if err := validateRepositoryUpdate(
		credential.UpdatedAt,
		expectedUpdatedAt,
	); err != nil {
		return Credential{}, err
	}

	stored, err := scanCredential(repository.db.QueryRow(
		ctx,
		`UPDATE auth.credentials
		 SET
		    kind = $3,
		    password_algorithm = $4,
		    password_hash = $5,
		    status = $6,
		    must_change_at_next_login = $7,
		    last_verified_at = $8,
		    revoked_at = $9,
		    updated_at = $10
		 WHERE id = $1::uuid
		   AND user_id = $2::uuid
		   AND updated_at = $11
		   AND created_at = $12
		 RETURNING `+credentialProjection,
		credential.ID,
		credential.UserID,
		credential.Kind,
		credential.PasswordAlgorithm,
		credential.PasswordHash.Encoded(),
		credential.Status,
		credential.MustChangeAtNextLogin,
		credential.LastVerifiedAt,
		credential.RevokedAt,
		credential.UpdatedAt,
		expectedUpdatedAt,
		credential.CreatedAt,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return Credential{}, ErrConcurrentRepositoryUpdate
	}
	if err != nil {
		return Credential{}, mapCredentialWriteError(
			"update identity credential",
			err,
		)
	}
	return stored, nil
}
