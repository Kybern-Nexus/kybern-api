package identity

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

const (
	testUserID       UserID       = "11111111-1111-4111-8111-111111111111"
	testCredentialID CredentialID = "22222222-2222-4222-8222-222222222222"
)

func TestNewUserNormalizesEmail(t *testing.T) {
	createdAt := testTime()
	user, err := NewUser(testUserID, " Admin@Example.COM ", createdAt)
	if err != nil {
		t.Fatalf("NewUser() error = %v", err)
	}
	if user.Email != "Admin@Example.COM" {
		t.Errorf("NewUser() Email = %q", user.Email)
	}
	if user.NormalizedEmail != "admin@example.com" {
		t.Errorf("NewUser() NormalizedEmail = %q", user.NormalizedEmail)
	}
	if user.Status != UserStatusPending || user.CanAuthenticate() {
		t.Errorf("NewUser() status/authenticatable = %q/%t", user.Status, user.CanAuthenticate())
	}

	activatedAt := createdAt.Add(time.Minute)
	user.Status = UserStatusActive
	user.StatusChangedAt = activatedAt
	user.UpdatedAt = activatedAt
	if err := user.Validate(); err != nil {
		t.Fatalf("active User.Validate() error = %v", err)
	}
	if !user.CanAuthenticate() {
		t.Error("active User.CanAuthenticate() = false")
	}
}

func TestUserValidateRejectsInvalidFields(t *testing.T) {
	createdAt := testTime()
	valid, err := NewUser(testUserID, "person@example.com", createdAt)
	if err != nil {
		t.Fatalf("NewUser() error = %v", err)
	}

	tests := []struct {
		name   string
		mutate func(*User)
		field  string
	}{
		{
			name:   "ID",
			mutate: func(user *User) { user.ID = "invalid" },
			field:  "user_id",
		},
		{
			name:   "email",
			mutate: func(user *User) { user.Email = "not an email" },
			field:  "email",
		},
		{
			name: "normalized email",
			mutate: func(user *User) {
				user.NormalizedEmail = "different@example.com"
			},
			field: "normalized_email",
		},
		{
			name:   "status",
			mutate: func(user *User) { user.Status = "unknown" },
			field:  "status",
		},
		{
			name: "status timeline",
			mutate: func(user *User) {
				user.StatusChangedAt = user.UpdatedAt.Add(time.Second)
			},
			field: "status_changed_at",
		},
		{
			name: "verification timeline",
			mutate: func(user *User) {
				verifiedAt := user.CreatedAt.Add(-time.Second)
				user.EmailVerifiedAt = &verifiedAt
			},
			field: "email_verified_at",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			user := valid
			test.mutate(&user)
			assertInvalidModelField(t, user.Validate(), test.field)
		})
	}
}

func TestPasswordCredentialModelsAlgorithmsAndLifecycle(t *testing.T) {
	createdAt := testTime()
	credential, err := NewPasswordCredential(NewPasswordCredentialParams{
		ID:          testCredentialID,
		UserID:      testUserID,
		Algorithm:   PasswordAlgorithmArgon2id,
		EncodedHash: "$argon2id$v=19$m=19456,t=2,p=1$c2FsdA$aGFzaA",
		CreatedAt:   createdAt,
	})
	if err != nil {
		t.Fatalf("NewPasswordCredential() error = %v", err)
	}
	if !credential.IsActive() || credential.Kind != CredentialKindPassword {
		t.Errorf("credential active/kind = %t/%q", credential.IsActive(), credential.Kind)
	}

	verifiedAt := createdAt.Add(time.Minute)
	credential.LastVerifiedAt = &verifiedAt
	credential.UpdatedAt = verifiedAt
	if err := credential.Validate(); err != nil {
		t.Fatalf("verified Credential.Validate() error = %v", err)
	}

	bcrypt, err := NewPasswordCredential(NewPasswordCredentialParams{
		ID:          testCredentialID,
		UserID:      testUserID,
		Algorithm:   PasswordAlgorithmBcrypt,
		EncodedHash: "$2a$10$012345678901234567890u012345678901234567890123456789012",
		CreatedAt:   createdAt,
	})
	if err != nil {
		t.Fatalf("bcrypt NewPasswordCredential() error = %v", err)
	}
	if bcrypt.PasswordAlgorithm != PasswordAlgorithmBcrypt {
		t.Errorf("bcrypt algorithm = %q", bcrypt.PasswordAlgorithm)
	}
}

func TestCredentialValidateRejectsInconsistentState(t *testing.T) {
	createdAt := testTime()
	valid, err := NewPasswordCredential(NewPasswordCredentialParams{
		ID:          testCredentialID,
		UserID:      testUserID,
		Algorithm:   PasswordAlgorithmArgon2id,
		EncodedHash: "$argon2id$v=19$m=19456,t=2,p=1$c2FsdA$aGFzaA",
		CreatedAt:   createdAt,
	})
	if err != nil {
		t.Fatalf("NewPasswordCredential() error = %v", err)
	}

	tests := []struct {
		name   string
		mutate func(*Credential)
		field  string
	}{
		{
			name: "algorithm/hash mismatch",
			mutate: func(credential *Credential) {
				credential.PasswordAlgorithm = PasswordAlgorithmBcrypt
			},
			field: "password_hash",
		},
		{
			name:   "unsupported kind",
			mutate: func(credential *Credential) { credential.Kind = "token" },
			field:  "credential_kind",
		},
		{
			name: "revoked without timestamp",
			mutate: func(credential *Credential) {
				credential.Status = CredentialStatusRevoked
			},
			field: "revoked_at",
		},
		{
			name: "active with revocation timestamp",
			mutate: func(credential *Credential) {
				revokedAt := credential.CreatedAt
				credential.RevokedAt = &revokedAt
			},
			field: "revoked_at",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			credential := valid
			test.mutate(&credential)
			assertInvalidModelField(t, credential.Validate(), test.field)
		})
	}

	revokedAt := createdAt.Add(time.Minute)
	revoked := valid
	revoked.Status = CredentialStatusRevoked
	revoked.RevokedAt = &revokedAt
	revoked.UpdatedAt = revokedAt
	if err := revoked.Validate(); err != nil {
		t.Fatalf("revoked Credential.Validate() error = %v", err)
	}
	if revoked.IsActive() {
		t.Error("revoked Credential.IsActive() = true")
	}
}

func TestPasswordHashCannotLeakThroughFormattingOrJSON(t *testing.T) {
	raw := "$argon2id$v=19$m=19456,t=2,p=1$c2FsdA$c2Vuc2l0aXZl"
	hash, err := NewPasswordHash(raw)
	if err != nil {
		t.Fatalf("NewPasswordHash() error = %v", err)
	}
	formatted := fmt.Sprintf("%s %v %+v %#v", hash, hash, hash, hash)
	if strings.Contains(formatted, raw) || !strings.Contains(formatted, redactedValue) {
		t.Errorf("formatted PasswordHash = %q", formatted)
	}
	if hash.Encoded() != raw {
		t.Error("PasswordHash.Encoded() did not return the explicit repository value")
	}
	_, err = json.Marshal(hash)
	if !errors.Is(err, ErrSensitiveValueSerialization) {
		t.Fatalf("json.Marshal(PasswordHash) error = %v", err)
	}
	credential, createErr := NewPasswordCredential(NewPasswordCredentialParams{
		ID:          testCredentialID,
		UserID:      testUserID,
		Algorithm:   PasswordAlgorithmArgon2id,
		EncodedHash: raw,
		CreatedAt:   testTime(),
	})
	if createErr != nil {
		t.Fatalf("NewPasswordCredential() error = %v", createErr)
	}
	formattedCredential := fmt.Sprintf("%+v", credential)
	if strings.Contains(formattedCredential, raw) {
		t.Errorf("formatted Credential leaked hash: %q", formattedCredential)
	}
	_, err = json.Marshal(credential)
	if !errors.Is(err, ErrSensitiveValueSerialization) {
		t.Fatalf("json.Marshal(Credential) error = %v", err)
	}
}

func assertInvalidModelField(t *testing.T, err error, field string) {
	t.Helper()
	if !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("error = %v, want ErrInvalidModel", err)
	}
	if !strings.Contains(err.Error(), field) {
		t.Errorf("error = %q, want field %q", err, field)
	}
}

func testTime() time.Time {
	return time.Date(2026, 7, 21, 18, 0, 0, 0, time.UTC)
}
