package identity

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

func TestLegacyPrincipalValidationAndFingerprint(t *testing.T) {
	at := time.Date(2026, 9, 1, 10, 0, 0, 123456789, time.UTC)
	u, err := NewUser(UserID(uuid.NewString()), "historical@example.test", at)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte("Synthetic test password 31!"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	c, err := NewPasswordCredential(NewPasswordCredentialParams{ID: CredentialID(uuid.NewString()), UserID: u.ID, Algorithm: PasswordAlgorithmBcrypt, EncodedHash: string(hash), CreatedAt: at, MustChangeAtNextLogin: true})
	if err != nil {
		t.Fatal(err)
	}
	p := LegacyPrincipal{User: u, Credential: &c}
	if err := p.validate(); err != nil {
		t.Fatal(err)
	}
	setup := LegacyPrincipal{User: u}
	if setup.validate() != nil || setup.fingerprint() == p.fingerprint() {
		t.Fatal("setup and selected-credential intent confused")
	}
	for _, change := range []func(*LegacyPrincipal){
		func(v *LegacyPrincipal) { v.User.Status = UserStatusActive },
		func(v *LegacyPrincipal) { v.User.EmailVerifiedAt = &at },
		func(v *LegacyPrincipal) { v.User.Status = UserStatusSuspended },
		func(v *LegacyPrincipal) { v.Credential.UserID = UserID(uuid.NewString()) },
		func(v *LegacyPrincipal) { v.Credential.Status = CredentialStatusRevoked },
		func(v *LegacyPrincipal) { v.Credential.LastVerifiedAt = &at },
		func(v *LegacyPrincipal) { v.Credential.CreatedAt = at.Add(-time.Second) },
		func(v *LegacyPrincipal) { v.Credential.PasswordAlgorithm = PasswordAlgorithmArgon2id },
	} {
		changed := p
		credential := *p.Credential
		changed.Credential = &credential
		change(&changed)
		if !errors.Is(changed.validate(), ErrLegacyImportConflict) {
			t.Fatal("invalid historical state accepted")
		}
	}
	zone := time.FixedZone("equivalent", 3600)
	equivalent := p
	equivalent.User.CreatedAt = at.In(zone)
	if equivalent.fingerprint() != p.fingerprint() {
		t.Fatal("timezone changed equivalent intent")
	}
	changed := p
	changed.User.Email = "different@example.test"
	if changed.fingerprint() == p.fingerprint() {
		t.Fatal("email absent from fingerprint")
	}
	if _, err := ImportLegacyPrincipal(t.Context(), nil, p); !errors.Is(err, ErrLegacyImportUnavailable) {
		t.Fatalf("nil transaction: %v", err)
	}
}
