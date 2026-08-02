package identity_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

func TestApplicantAccessPostgreSQLLifecycle(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	pool := testDatabase.OpenPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	recovery, err := identity.NewPostgreSQLRecoveryService(pool, identity.DefaultRecoveryConfig())
	if err != nil {
		t.Fatalf("NewPostgreSQLRecoveryService() error = %v", err)
	}
	service, err := identity.NewPostgreSQLApplicantAccessService(pool, recovery)
	if err != nil {
		t.Fatalf("NewPostgreSQLApplicantAccessService() error = %v", err)
	}

	delivery, err := service.RequestVerification(ctx, "learner@example.com")
	if err != nil || delivery == nil {
		t.Fatalf("RequestVerification() = %+v, %v", delivery, err)
	}
	created, err := service.Confirm(ctx, delivery.Token.Encoded())
	if err != nil {
		t.Fatalf("Confirm() error = %v", err)
	}
	if created.Secret == created.CSRF || len(created.Secret) != 43 || len(created.CSRF) != 43 || !created.ExpiresAt.After(created.CreatedAt) {
		t.Fatalf("created session = %+v", created)
	}

	principal, err := service.Verify(ctx, created.Secret, created.CSRF, true)
	if err != nil || principal.UserID != created.UserID || principal.SessionID != created.ID {
		t.Fatalf("Verify() = %+v, %v", principal, err)
	}
	if _, err := service.Verify(ctx, created.Secret, "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", true); !errors.Is(err, identity.ErrInvalidApplicantSession) {
		t.Fatalf("wrong CSRF error = %v", err)
	}
	if _, err := service.Confirm(ctx, delivery.Token.Encoded()); !errors.Is(err, identity.ErrInvalidEmailVerification) {
		t.Fatalf("replayed verification error = %v", err)
	}

	var storedSecret, storedCSRF []byte
	if err := pool.QueryRow(ctx, `SELECT secret_digest, csrf_digest FROM auth.applicant_sessions WHERE id = $1::uuid`, created.ID).Scan(&storedSecret, &storedCSRF); err != nil {
		t.Fatalf("read stored digests: %v", err)
	}
	secretDigest, csrfDigest := sha256.Sum256([]byte(created.Secret)), sha256.Sum256([]byte(created.CSRF))
	if string(storedSecret) != string(secretDigest[:]) || string(storedCSRF) != string(csrfDigest[:]) {
		t.Fatal("stored applicant-session values are not the expected digests")
	}
	if string(storedSecret) == created.Secret || string(storedCSRF) == created.CSRF {
		t.Fatal("raw applicant-session secret was stored")
	}

	user, err := identity.NewUserRepository(pool).FindByID(ctx, created.UserID)
	if err != nil || user.Status != identity.UserStatusActive || user.EmailVerifiedAt == nil {
		t.Fatalf("verified applicant user = %+v, %v", user, err)
	}

	returningDelivery, err := service.RequestVerification(ctx, user.Email)
	if err != nil || returningDelivery == nil {
		t.Fatalf("returning RequestVerification() = %+v, %v", returningDelivery, err)
	}
	returningSession, err := service.Confirm(ctx, returningDelivery.Token.Encoded())
	if err != nil {
		t.Fatalf("returning Confirm() error = %v", err)
	}
	if returningSession.UserID != created.UserID {
		t.Fatalf("returning session user = %s, want %s", returningSession.UserID, created.UserID)
	}
	if _, err := service.Verify(ctx, returningSession.Secret, returningSession.CSRF, true); err != nil {
		t.Fatalf("returning Verify() error = %v", err)
	}
	if _, err := service.Confirm(ctx, returningDelivery.Token.Encoded()); !errors.Is(err, identity.ErrInvalidEmailVerification) {
		t.Fatalf("replayed returning link error = %v", err)
	}
	returningDigest, err := returningDelivery.Token.Digest()
	if err != nil {
		t.Fatalf("returning token digest: %v", err)
	}
	var storedReturningDigest []byte
	var consumedAt *time.Time
	if err := pool.QueryRow(ctx, `
		SELECT secret_digest, consumed_at
		FROM auth.applicant_access_tokens
		WHERE user_id = $1::uuid`, created.UserID).Scan(&storedReturningDigest, &consumedAt); err != nil {
		t.Fatalf("read returning access token: %v", err)
	}
	wantReturningDigest := returningDigest.Bytes()
	if string(storedReturningDigest) != string(wantReturningDigest) || consumedAt == nil {
		t.Fatal("returning applicant-access token was not stored as a consumed digest")
	}
	if string(storedReturningDigest) == returningDelivery.Token.Encoded() {
		t.Fatal("raw returning applicant-access token was stored")
	}
	if err := service.Revoke(ctx, created.Secret); err != nil {
		t.Fatalf("Revoke() error = %v", err)
	}
	if _, err := service.Verify(ctx, created.Secret, created.CSRF, false); !errors.Is(err, identity.ErrInvalidApplicantSession) {
		t.Fatalf("revoked Verify() error = %v", err)
	}
	if err := service.Revoke(ctx, returningSession.Secret); err != nil {
		t.Fatalf("returning Revoke() error = %v", err)
	}
}
