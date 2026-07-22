package identity

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestSessionRepositoryVerifiesUsableSessionByDigest(t *testing.T) {
	createdAt := testTime()
	secret := deterministicSessionSecret(t, 31)
	csrfSecret := deterministicCSRFSecret(t, 63)
	session := sessionForSecrets(t, createdAt, secret, csrfSecret)
	database := &repositoryDatabase{row: storedSessionRow(session)}
	repository := NewSessionRepository(database)

	verified, err := repository.Verify(
		context.Background(),
		secret,
		createdAt.Add(time.Minute),
	)
	if err != nil {
		t.Fatalf("Verify() error = %v", err)
	}
	if verified.ID != session.ID || verified.UserID != session.UserID {
		t.Errorf("Verify() session = %+v", verified)
	}
	if !strings.Contains(database.query, "s.secret_digest = $1") ||
		!strings.Contains(database.query, "u.status = 'active'") ||
		!strings.Contains(database.query, "c.status = 'active'") ||
		!strings.Contains(database.query, "f.status = 'active'") {
		t.Errorf("Verify() query omitted an authoritative state check: %q", database.query)
	}
	if len(database.arguments) != 2 {
		t.Fatalf("Verify() argument count = %d, want 2", len(database.arguments))
	}
	boundDigest, ok := database.arguments[0].([]byte)
	if !ok || bytes.Equal(boundDigest, []byte(secret.Encoded())) {
		t.Error("Verify() did not bind only a session-secret digest")
	}
}

func TestSessionRepositoryReturnsNonEnumeratingVerificationFailure(t *testing.T) {
	secret := deterministicSessionSecret(t, 17)
	database := &repositoryDatabase{row: repositoryRow{scan: func(...any) error {
		return pgx.ErrNoRows
	}}}
	_, err := NewSessionRepository(database).Verify(
		context.Background(),
		secret,
		testTime(),
	)
	if !errors.Is(err, ErrSessionNotUsable) {
		t.Fatalf("Verify() error = %v, want ErrSessionNotUsable", err)
	}
	if strings.Contains(err.Error(), secret.Encoded()) {
		t.Errorf("Verify() error leaked the submitted secret: %v", err)
	}
}

func TestSessionRepositorySanitizesVerificationDatabaseErrors(t *testing.T) {
	secret := deterministicSessionSecret(t, 11)
	database := &repositoryDatabase{row: repositoryRow{scan: func(...any) error {
		return &pgconn.PgError{
			Code:    "XX000",
			Message: "database detail contains " + secret.Encoded(),
			Detail:  secret.Encoded(),
		}
	}}}
	_, err := NewSessionRepository(database).Verify(
		context.Background(),
		secret,
		testTime(),
	)
	if !errors.Is(err, ErrRepositoryFailure) {
		t.Fatalf("Verify() error = %v, want ErrRepositoryFailure", err)
	}
	if strings.Contains(err.Error(), secret.Encoded()) {
		t.Errorf("Verify() error leaked the submitted secret: %v", err)
	}
}

func TestSessionRepositoryValidatesBeforeStartingTransaction(t *testing.T) {
	database := &repositoryDatabase{}
	repository := NewSessionRepository(database)
	_, err := repository.Create(context.Background(), CreateSessionParams{
		FamilyID:          testSessionFamilyID,
		SessionID:         testSessionID,
		UserID:            "invalid-user-id",
		AuthenticatedBy:   testCredentialID,
		CreatedAt:         testTime(),
		IdleExpiresAt:     testTime().Add(time.Hour),
		AbsoluteExpiresAt: testTime().Add(2 * time.Hour),
	})
	if !errors.Is(err, ErrInvalidModel) || database.transactionCalls != 0 {
		t.Errorf("Create() error/transactions = %v/%d", err, database.transactionCalls)
	}

	_, err = repository.Rotate(context.Background(), RotateSessionParams{})
	if !errors.Is(err, ErrInvalidModel) || database.transactionCalls != 0 {
		t.Errorf("Rotate() error/transactions = %v/%d", err, database.transactionCalls)
	}

	_, err = repository.VerifyAndRecordActivity(
		context.Background(),
		deterministicSessionSecret(t, 7),
		testTime(),
		-time.Second,
	)
	if !errors.Is(err, ErrInvalidModel) || database.transactionCalls != 0 {
		t.Errorf(
			"VerifyAndRecordActivity() error/transactions = %v/%d",
			err,
			database.transactionCalls,
		)
	}
}

func TestSessionRepositoryRequiresDatabase(t *testing.T) {
	_, err := NewSessionRepository(nil).Verify(
		context.Background(),
		SessionSecret{},
		testTime(),
	)
	if !errors.Is(err, ErrRepositoryUnavailable) {
		t.Fatalf("Verify() error = %v, want ErrRepositoryUnavailable", err)
	}
}

func TestSessionRepositoryDoesNotStartTransactionWhenSecretGenerationFails(
	t *testing.T,
) {
	database := &repositoryDatabase{}
	repository := NewSessionRepository(database)
	repository.secrets = &SessionSecretGenerator{
		random: sessionFailingReader{err: errors.New("sensitive random failure")},
	}
	createdAt := testTime()
	_, err := repository.Create(context.Background(), CreateSessionParams{
		FamilyID:          testSessionFamilyID,
		SessionID:         testSessionID,
		UserID:            testUserID,
		AuthenticatedBy:   testCredentialID,
		CreatedAt:         createdAt,
		IdleExpiresAt:     createdAt.Add(30 * time.Minute),
		AbsoluteExpiresAt: createdAt.Add(12 * time.Hour),
	})
	if !errors.Is(err, ErrSessionSecretGenerationFailed) {
		t.Fatalf("Create() error = %v", err)
	}
	if database.transactionCalls != 0 {
		t.Errorf("Create() transaction calls = %d, want 0", database.transactionCalls)
	}
}

func deterministicSessionSecret(t *testing.T, value byte) SessionSecret {
	t.Helper()
	encoded := base64.RawURLEncoding.EncodeToString(
		bytes.Repeat([]byte{value}, sessionSecretSize),
	)
	secret, err := NewSessionSecret(encoded)
	if err != nil {
		t.Fatalf("NewSessionSecret() error = %v", err)
	}
	return secret
}

func deterministicCSRFSecret(t *testing.T, value byte) CSRFSecret {
	t.Helper()
	encoded := base64.RawURLEncoding.EncodeToString(
		bytes.Repeat([]byte{value}, sessionSecretSize),
	)
	secret, err := NewCSRFSecret(encoded)
	if err != nil {
		t.Fatalf("NewCSRFSecret() error = %v", err)
	}
	return secret
}

func sessionForSecrets(
	t *testing.T,
	createdAt time.Time,
	secret SessionSecret,
	csrfSecret CSRFSecret,
) Session {
	t.Helper()
	digest, err := secret.Digest()
	if err != nil {
		t.Fatalf("SessionSecret.Digest() error = %v", err)
	}
	csrfDigest, err := csrfSecret.Digest()
	if err != nil {
		t.Fatalf("CSRFSecret.Digest() error = %v", err)
	}
	session, err := NewSession(NewSessionParams{
		ID:                testSessionID,
		FamilyID:          testSessionFamilyID,
		UserID:            testUserID,
		AuthenticatedBy:   testCredentialID,
		SecretDigest:      digest,
		CSRFSecretDigest:  csrfDigest,
		ClientIP:          "192.0.2.10",
		UserAgent:         "Kybern session repository test",
		CreatedAt:         createdAt,
		IdleExpiresAt:     createdAt.Add(30 * time.Minute),
		AbsoluteExpiresAt: createdAt.Add(12 * time.Hour),
	})
	if err != nil {
		t.Fatalf("NewSession() error = %v", err)
	}
	return session
}

func storedSessionRow(session Session) pgx.Row {
	return repositoryRow{scan: func(destinations ...any) error {
		*destinations[0].(*string) = string(session.ID)
		*destinations[1].(*string) = string(session.FamilyID)
		*destinations[2].(*string) = string(session.UserID)
		*destinations[3].(*string) = string(session.AuthenticatedBy)
		*destinations[4].(*[]byte) = session.SecretDigest.Bytes()
		*destinations[5].(*[]byte) = session.CSRFSecretDigest.Bytes()
		*destinations[6].(*string) = string(session.Status)
		*destinations[7].(*string) = session.ClientIP
		*destinations[8].(*string) = session.UserAgent
		*destinations[9].(*time.Time) = session.LastSeenAt
		*destinations[10].(*time.Time) = session.IdleExpiresAt
		*destinations[11].(*time.Time) = session.AbsoluteExpiresAt
		*destinations[12].(**time.Time) = session.SupersededAt
		if session.SupersededBySessionID != nil {
			value := string(*session.SupersededBySessionID)
			*destinations[13].(**string) = &value
		}
		*destinations[14].(**time.Time) = session.RevokedAt
		if session.RevocationReason != "" {
			value := session.RevocationReason
			*destinations[15].(**string) = &value
		}
		*destinations[16].(*time.Time) = session.CreatedAt
		*destinations[17].(*time.Time) = session.UpdatedAt
		return nil
	}}
}
