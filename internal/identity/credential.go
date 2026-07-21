package identity

import (
	"strings"
	"time"
)

type CredentialKind string

const CredentialKindPassword CredentialKind = "password"

type PasswordAlgorithm string

const (
	PasswordAlgorithmArgon2id PasswordAlgorithm = "argon2id"
	PasswordAlgorithmBcrypt   PasswordAlgorithm = "bcrypt"
)

type CredentialStatus string

const (
	CredentialStatusActive  CredentialStatus = "active"
	CredentialStatusRevoked CredentialStatus = "revoked"
)

type Credential struct {
	ID                    CredentialID
	UserID                UserID
	Kind                  CredentialKind
	PasswordAlgorithm     PasswordAlgorithm
	PasswordHash          PasswordHash
	Status                CredentialStatus
	MustChangeAtNextLogin bool
	LastVerifiedAt        *time.Time
	RevokedAt             *time.Time
	CreatedAt             time.Time
	UpdatedAt             time.Time
}

type NewPasswordCredentialParams struct {
	ID                    CredentialID
	UserID                UserID
	Algorithm             PasswordAlgorithm
	EncodedHash           string
	MustChangeAtNextLogin bool
	CreatedAt             time.Time
}

func NewPasswordCredential(
	params NewPasswordCredentialParams,
) (Credential, error) {
	hash, err := NewPasswordHash(params.EncodedHash)
	if err != nil {
		return Credential{}, err
	}
	credential := Credential{
		ID:                    params.ID,
		UserID:                params.UserID,
		Kind:                  CredentialKindPassword,
		PasswordAlgorithm:     params.Algorithm,
		PasswordHash:          hash,
		Status:                CredentialStatusActive,
		MustChangeAtNextLogin: params.MustChangeAtNextLogin,
		CreatedAt:             params.CreatedAt,
		UpdatedAt:             params.CreatedAt,
	}
	if err := credential.Validate(); err != nil {
		return Credential{}, err
	}
	return credential, nil
}

func (credential Credential) Validate() error {
	if err := validateCredentialID(credential.ID); err != nil {
		return err
	}
	if err := validateUserID(credential.UserID); err != nil {
		return err
	}
	if credential.Kind != CredentialKindPassword {
		return invalidField("credential_kind", "is unsupported")
	}
	if !credential.PasswordAlgorithm.valid() {
		return invalidField("password_algorithm", "is unsupported")
	}
	if credential.PasswordHash.empty() {
		return invalidField("password_hash", "is required")
	}
	if !credential.hashMatchesAlgorithm() {
		return invalidField(
			"password_hash",
			"does not match password_algorithm",
		)
	}
	if !credential.Status.valid() {
		return invalidField("credential_status", "is unsupported")
	}
	if err := validateTimeline(credential.CreatedAt, credential.UpdatedAt); err != nil {
		return err
	}
	if credential.LastVerifiedAt != nil &&
		(credential.LastVerifiedAt.Before(credential.CreatedAt) ||
			credential.LastVerifiedAt.After(credential.UpdatedAt)) {
		return invalidField(
			"last_verified_at",
			"must be within the model timeline",
		)
	}
	if credential.Status == CredentialStatusActive && credential.RevokedAt != nil {
		return invalidField("revoked_at", "must be empty for an active credential")
	}
	if credential.Status == CredentialStatusRevoked {
		if credential.RevokedAt == nil {
			return invalidField("revoked_at", "is required for a revoked credential")
		}
		if credential.RevokedAt.Before(credential.CreatedAt) ||
			credential.RevokedAt.After(credential.UpdatedAt) {
			return invalidField("revoked_at", "must be within the model timeline")
		}
	}
	return nil
}

func (credential Credential) hashMatchesAlgorithm() bool {
	encoded := credential.PasswordHash.Encoded()
	switch credential.PasswordAlgorithm {
	case PasswordAlgorithmArgon2id:
		return strings.HasPrefix(encoded, "$argon2id$")
	case PasswordAlgorithmBcrypt:
		return strings.HasPrefix(encoded, "$2a$") ||
			strings.HasPrefix(encoded, "$2b$") ||
			strings.HasPrefix(encoded, "$2y$")
	default:
		return false
	}
}

func (algorithm PasswordAlgorithm) valid() bool {
	return algorithm == PasswordAlgorithmArgon2id ||
		algorithm == PasswordAlgorithmBcrypt
}

func (status CredentialStatus) valid() bool {
	return status == CredentialStatusActive ||
		status == CredentialStatusRevoked
}

func (credential Credential) IsActive() bool {
	return credential.Status == CredentialStatusActive
}
