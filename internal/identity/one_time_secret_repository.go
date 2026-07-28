package identity

import (
	"context"
	"errors"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/jackc/pgx/v5"
)

const oneTimeSecretProjection = `
    id::text,
    user_id::text,
    purpose,
    secret_digest,
    status,
    consumed_at,
    revoked_at,
    revocation_reason,
    expires_at,
    created_at,
    updated_at`

type OneTimeSecretRepository struct {
	db database.DBTX
}

func NewOneTimeSecretRepository(db database.DBTX) *OneTimeSecretRepository {
	return &OneTimeSecretRepository{db: db}
}

func (repository *OneTimeSecretRepository) available() error {
	if repository == nil || repository.db == nil {
		return ErrRepositoryUnavailable
	}
	return nil
}

func (repository *OneTimeSecretRepository) Create(
	ctx context.Context,
	secret OneTimeSecret,
) (OneTimeSecret, error) {
	if err := repository.available(); err != nil {
		return OneTimeSecret{}, err
	}
	if err := secret.Validate(); err != nil {
		return OneTimeSecret{}, err
	}
	digest := secret.Digest.Bytes()
	defer clear(digest)
	stored, err := scanOneTimeSecret(repository.db.QueryRow(ctx, `
		INSERT INTO auth.one_time_secrets (
		    id, user_id, purpose, secret_digest, status,
		    consumed_at, revoked_at, revocation_reason,
		    expires_at, created_at, updated_at
		) VALUES (
		    $1::uuid, $2::uuid, $3, $4, $5,
		    $6, $7, NULLIF($8, ''), $9, $10, $11
		)
		RETURNING `+oneTimeSecretProjection,
		secret.ID, secret.UserID, secret.Purpose, digest, secret.Status,
		secret.ConsumedAt, secret.RevokedAt, secret.RevocationReason,
		secret.ExpiresAt, secret.CreatedAt, secret.UpdatedAt,
	))
	if err != nil {
		return OneTimeSecret{}, mapOneTimeSecretWriteError(
			"create identity one-time secret", err,
		)
	}
	return stored, nil
}

func (repository *OneTimeSecretRepository) FindByDigest(
	ctx context.Context,
	digest SecretDigest,
	purpose OneTimeSecretPurpose,
) (OneTimeSecret, error) {
	if err := repository.available(); err != nil {
		return OneTimeSecret{}, err
	}
	if digest.empty() {
		return OneTimeSecret{}, invalidField("secret_digest", "is required")
	}
	if !purpose.valid() {
		return OneTimeSecret{}, invalidField("one_time_secret_purpose", "is unsupported")
	}
	digestBytes := digest.Bytes()
	defer clear(digestBytes)
	secret, err := scanOneTimeSecret(repository.db.QueryRow(ctx, `
		SELECT `+oneTimeSecretProjection+`
		FROM auth.one_time_secrets
		WHERE secret_digest = $1 AND purpose = $2`,
		digestBytes, purpose,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return OneTimeSecret{}, ErrOneTimeSecretNotFound
	}
	if err != nil {
		return OneTimeSecret{}, mapSessionReadError(
			"find identity one-time secret", err,
		)
	}
	return secret, nil
}

func (repository *OneTimeSecretRepository) Consume(
	ctx context.Context,
	digest SecretDigest,
	purpose OneTimeSecretPurpose,
	consumedAt time.Time,
) (OneTimeSecret, error) {
	if err := repository.available(); err != nil {
		return OneTimeSecret{}, err
	}
	if digest.empty() {
		return OneTimeSecret{}, invalidField("secret_digest", "is required")
	}
	if !purpose.valid() {
		return OneTimeSecret{}, invalidField("one_time_secret_purpose", "is unsupported")
	}
	if err := validateTime("consumed_at", consumedAt); err != nil {
		return OneTimeSecret{}, err
	}
	digestBytes := digest.Bytes()
	defer clear(digestBytes)
	secret, err := scanOneTimeSecret(repository.db.QueryRow(ctx, `
		UPDATE auth.one_time_secrets
		SET status = 'consumed', consumed_at = $3, updated_at = $3
		WHERE secret_digest = $1
		  AND purpose = $2
		  AND status = 'active'
		  AND created_at <= $3
		  AND expires_at > $3
		RETURNING `+oneTimeSecretProjection,
		digestBytes, purpose, consumedAt,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return OneTimeSecret{}, ErrOneTimeSecretNotUsable
	}
	if err != nil {
		return OneTimeSecret{}, mapOneTimeSecretWriteError(
			"consume identity one-time secret", err,
		)
	}
	return secret, nil
}

func (repository *OneTimeSecretRepository) Revoke(
	ctx context.Context,
	id OneTimeSecretID,
	purpose OneTimeSecretPurpose,
	revokedAt time.Time,
	reason string,
) (OneTimeSecret, error) {
	if err := repository.available(); err != nil {
		return OneTimeSecret{}, err
	}
	if err := validateOneTimeSecretID(id); err != nil {
		return OneTimeSecret{}, err
	}
	if !purpose.valid() {
		return OneTimeSecret{}, invalidField("one_time_secret_purpose", "is unsupported")
	}
	if err := validateTime("revoked_at", revokedAt); err != nil {
		return OneTimeSecret{}, err
	}
	if err := validateReason("revocation_reason", reason); err != nil {
		return OneTimeSecret{}, err
	}
	secret, err := scanOneTimeSecret(repository.db.QueryRow(ctx, `
		UPDATE auth.one_time_secrets
		SET status = 'revoked',
		    revoked_at = $3,
		    revocation_reason = $4,
		    updated_at = $3
		WHERE id = $1::uuid
		  AND purpose = $2
		  AND status = 'active'
		  AND created_at <= $3
		RETURNING `+oneTimeSecretProjection,
		id, purpose, revokedAt, reason,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return OneTimeSecret{}, ErrOneTimeSecretNotUsable
	}
	if err != nil {
		return OneTimeSecret{}, mapOneTimeSecretWriteError(
			"revoke identity one-time secret", err,
		)
	}
	return secret, nil
}
