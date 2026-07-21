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
	testSessionFamilyID SessionFamilyID = "77777777-7777-4777-8777-777777777777"
	testSessionID       SessionID       = "88888888-8888-4888-8888-888888888888"
	testReplacementID   SessionID       = "99999999-9999-4999-8999-999999999999"
	testOneTimeSecretID OneTimeSecretID = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
)

func TestSecretDigestCopiesAndRedactsValue(t *testing.T) {
	raw := digestBytes(1)
	digest, err := NewSecretDigest(raw)
	if err != nil {
		t.Fatalf("NewSecretDigest() error = %v", err)
	}
	raw[0] = 99
	if digest.Bytes()[0] != 1 {
		t.Error("NewSecretDigest() retained the caller's mutable slice")
	}
	returned := digest.Bytes()
	returned[0] = 42
	if digest.Bytes()[0] != 1 {
		t.Error("SecretDigest.Bytes() exposed internal storage")
	}
	formatted := fmt.Sprintf("%s %v %+v %#v", digest, digest, digest, digest)
	if !strings.Contains(formatted, redactedValue) || strings.Contains(formatted, "1 2 3") {
		t.Errorf("formatted SecretDigest = %q", formatted)
	}
	_, err = json.Marshal(digest)
	if !errors.Is(err, ErrSensitiveValueSerialization) {
		t.Fatalf("json.Marshal(SecretDigest) error = %v", err)
	}
	_, err = NewSecretDigest(make([]byte, secretDigestSize))
	assertInvalidModelField(t, err, "secret_digest")
	_, err = NewSecretDigest([]byte{1})
	assertInvalidModelField(t, err, "secret_digest")
}

func TestSessionFamilyLifecycle(t *testing.T) {
	createdAt := testTime()
	family, err := NewSessionFamily(testSessionFamilyID, testUserID, createdAt)
	if err != nil {
		t.Fatalf("NewSessionFamily() error = %v", err)
	}

	revokedAt := createdAt.Add(time.Minute)
	family.Status = SessionFamilyStatusRevoked
	family.RevokedAt = &revokedAt
	family.RevocationReason = "password_compromised"
	family.UpdatedAt = revokedAt
	if err := family.Validate(); err != nil {
		t.Fatalf("revoked SessionFamily.Validate() error = %v", err)
	}

	family.RevocationReason = " "
	assertInvalidModelField(t, family.Validate(), "revocation_reason")

	active, err := NewSessionFamily(testSessionFamilyID, testUserID, createdAt)
	if err != nil {
		t.Fatalf("NewSessionFamily() error = %v", err)
	}
	active.RevokedAt = &revokedAt
	assertInvalidModelField(t, active.Validate(), "session_family_status")
}

func TestNewSessionAndExpiryBoundaries(t *testing.T) {
	createdAt := testTime()
	session := newValidSession(t, createdAt)

	if !session.UsableAt(createdAt) {
		t.Error("Session.UsableAt() = false at creation")
	}
	if !session.UsableAt(createdAt.Add(29 * time.Minute)) {
		t.Error("Session.UsableAt() = false before idle expiry")
	}
	if session.UsableAt(session.IdleExpiresAt) {
		t.Error("Session.UsableAt() = true at idle expiry")
	}
	if session.UsableAt(createdAt.Add(-time.Nanosecond)) {
		t.Error("Session.UsableAt() = true before creation")
	}
	formatted := fmt.Sprintf("%+v", session)
	if !strings.Contains(formatted, redactedValue) {
		t.Errorf("formatted Session did not redact secret digests: %q", formatted)
	}
	_, err := json.Marshal(session)
	if !errors.Is(err, ErrSensitiveValueSerialization) {
		t.Fatalf("json.Marshal(Session) error = %v", err)
	}
}

func TestSessionValidateTerminalStates(t *testing.T) {
	createdAt := testTime()
	session := newValidSession(t, createdAt)

	supersededAt := createdAt.Add(time.Minute)
	session.Status = SessionStatusSuperseded
	session.SupersededAt = &supersededAt
	replacementID := testReplacementID
	session.SupersededBySessionID = &replacementID
	session.UpdatedAt = supersededAt
	if err := session.Validate(); err != nil {
		t.Fatalf("superseded Session.Validate() error = %v", err)
	}
	if session.UsableAt(createdAt.Add(30 * time.Second)) {
		t.Error("superseded Session.UsableAt() = true")
	}

	revoked := newValidSession(t, createdAt)
	revokedAt := createdAt.Add(time.Minute)
	revoked.Status = SessionStatusRevoked
	revoked.RevokedAt = &revokedAt
	revoked.RevocationReason = "logout"
	revoked.UpdatedAt = revokedAt
	if err := revoked.Validate(); err != nil {
		t.Fatalf("revoked Session.Validate() error = %v", err)
	}

	invalid := newValidSession(t, createdAt)
	invalid.CSRFSecretDigest = invalid.SecretDigest
	assertInvalidModelField(t, invalid.Validate(), "csrf_secret_digest")

	invalid = newValidSession(t, createdAt)
	invalid.Status = SessionStatusSuperseded
	assertInvalidModelField(t, invalid.Validate(), "superseded_at")

	invalid = newValidSession(t, createdAt)
	invalid.ClientIP = "not-an-ip"
	assertInvalidModelField(t, invalid.Validate(), "client_ip")

	invalid = newValidSession(t, createdAt)
	invalid.IdleExpiresAt = invalid.AbsoluteExpiresAt.Add(time.Second)
	assertInvalidModelField(t, invalid.Validate(), "idle_expires_at")

	invalid = newValidSession(t, createdAt)
	invalid.UserAgent = strings.Repeat("x", maxUserAgentLength+1)
	assertInvalidModelField(t, invalid.Validate(), "user_agent")
}

func TestOneTimeSecretLifecycle(t *testing.T) {
	createdAt := testTime()
	digest, err := NewSecretDigest(digestBytes(3))
	if err != nil {
		t.Fatalf("NewSecretDigest() error = %v", err)
	}
	secret := OneTimeSecret{
		ID:        testOneTimeSecretID,
		UserID:    testUserID,
		Purpose:   OneTimeSecretPurposePasswordReset,
		Digest:    digest,
		Status:    OneTimeSecretStatusActive,
		ExpiresAt: createdAt.Add(15 * time.Minute),
		CreatedAt: createdAt,
		UpdatedAt: createdAt,
	}
	if err := secret.Validate(); err != nil {
		t.Fatalf("OneTimeSecret.Validate() error = %v", err)
	}
	if !secret.UsableAt(createdAt) || secret.UsableAt(secret.ExpiresAt) {
		t.Errorf("OneTimeSecret.UsableAt() boundaries are incorrect")
	}

	consumedAt := createdAt.Add(time.Minute)
	secret.Status = OneTimeSecretStatusConsumed
	secret.ConsumedAt = &consumedAt
	secret.UpdatedAt = consumedAt
	if err := secret.Validate(); err != nil {
		t.Fatalf("consumed OneTimeSecret.Validate() error = %v", err)
	}
	if secret.UsableAt(consumedAt) {
		t.Error("consumed OneTimeSecret.UsableAt() = true")
	}

	secret.Status = OneTimeSecretStatusRevoked
	secret.ConsumedAt = nil
	secret.RevokedAt = nil
	secret.RevocationReason = "compromised"
	assertInvalidModelField(t, secret.Validate(), "revoked_at")

	revokedAt := createdAt.Add(2 * time.Minute)
	secret.RevokedAt = &revokedAt
	secret.UpdatedAt = revokedAt
	if err := secret.Validate(); err != nil {
		t.Fatalf("revoked OneTimeSecret.Validate() error = %v", err)
	}

	consumedAfterExpiry := secret
	consumedAfterExpiry.Status = OneTimeSecretStatusConsumed
	consumedAfterExpiry.RevokedAt = nil
	consumedAfterExpiry.RevocationReason = ""
	lateConsumption := consumedAfterExpiry.ExpiresAt
	consumedAfterExpiry.ConsumedAt = &lateConsumption
	consumedAfterExpiry.UpdatedAt = lateConsumption
	assertInvalidModelField(t, consumedAfterExpiry.Validate(), "consumed_at")
}

func newValidSession(t *testing.T, createdAt time.Time) Session {
	t.Helper()
	digest, err := NewSecretDigest(digestBytes(1))
	if err != nil {
		t.Fatalf("NewSecretDigest(session) error = %v", err)
	}
	csrfDigest, err := NewSecretDigest(digestBytes(2))
	if err != nil {
		t.Fatalf("NewSecretDigest(csrf) error = %v", err)
	}
	session, err := NewSession(NewSessionParams{
		ID:                testSessionID,
		FamilyID:          testSessionFamilyID,
		UserID:            testUserID,
		AuthenticatedBy:   testCredentialID,
		SecretDigest:      digest,
		CSRFSecretDigest:  csrfDigest,
		ClientIP:          "192.0.2.10",
		UserAgent:         "Kybern identity test",
		CreatedAt:         createdAt,
		IdleExpiresAt:     createdAt.Add(30 * time.Minute),
		AbsoluteExpiresAt: createdAt.Add(12 * time.Hour),
	})
	if err != nil {
		t.Fatalf("NewSession() error = %v", err)
	}
	return session
}

func digestBytes(offset byte) []byte {
	value := make([]byte, secretDigestSize)
	for index := range value {
		value[index] = byte(index) + offset
	}
	return value
}
