package identity_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"golang.org/x/crypto/bcrypt"
)

const (
	authUseCaseUserID        identity.UserID       = "b1111111-1111-4111-8111-111111111111"
	authUseCaseCredentialID  identity.CredentialID = "b2222222-2222-4222-8222-222222222222"
	authUseCaseFailedFamily                        = "baaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"
	authUseCaseFailedSession                       = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb"
	authUseCaseFamilyOne                           = "b3333333-3333-4333-8333-333333333333"
	authUseCaseSessionOne                          = "b4444444-4444-4444-8444-444444444444"
	authUseCaseRefreshOne                          = "b5555555-5555-4555-8555-555555555555"
	authUseCaseReplayID                            = "b6666666-6666-4666-8666-666666666666"
	authUseCaseFamilyTwo                           = "b7777777-7777-4777-8777-777777777777"
	authUseCaseSessionTwo                          = "b8888888-8888-4888-8888-888888888888"
)

type integrationAuthenticationClock struct {
	now time.Time
}

func (clock *integrationAuthenticationClock) Now() time.Time { return clock.now }

type integrationAuthenticationIDs struct {
	values []string
}

func (ids *integrationAuthenticationIDs) NewID() (string, error) {
	if len(ids.values) == 0 {
		return "", errors.New("authentication integration ID sequence exhausted")
	}
	value := ids.values[0]
	ids.values = ids.values[1:]
	return value, nil
}

func TestAuthenticationUseCasesAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(
		t,
		integration.WithMigrations(migrations.Files),
	)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool := testDatabase.OpenPool(t)
	users := identity.NewUserRepository(pool)
	credentials := identity.NewCredentialRepository(pool)
	baseTime := time.Now().UTC().Truncate(time.Microsecond)
	password := []byte("legacy password ready for safe migration")
	defer clear(password)

	user := createIntegrationUser(
		t,
		ctx,
		users,
		authUseCaseUserID,
		"login@example.com",
		baseTime,
	)
	user = assertUserUpdates(t, ctx, users, user)
	encodedBcrypt, err := bcrypt.GenerateFromPassword(password, 10)
	if err != nil {
		t.Fatalf("generate bcrypt fixture: %v", err)
	}
	bcryptHash, err := identity.NewPasswordHash(string(encodedBcrypt))
	clear(encodedBcrypt)
	if err != nil {
		t.Fatalf("parse bcrypt fixture: %v", err)
	}
	credential, err := identity.NewPasswordCredential(
		identity.NewPasswordCredentialParams{
			ID:                    authUseCaseCredentialID,
			UserID:                user.ID,
			Algorithm:             identity.PasswordAlgorithmBcrypt,
			EncodedHash:           bcryptHash.Encoded(),
			MustChangeAtNextLogin: true,
			CreatedAt:             baseTime,
		},
	)
	if err != nil {
		t.Fatalf("create bcrypt credential: %v", err)
	}
	credential, err = credentials.Create(ctx, credential)
	if err != nil {
		t.Fatalf("store bcrypt credential: %v", err)
	}

	clock := &integrationAuthenticationClock{now: baseTime.Add(2 * time.Minute)}
	ids := &integrationAuthenticationIDs{values: []string{
		authUseCaseFailedFamily,
		authUseCaseFailedSession,
		authUseCaseFamilyOne,
		authUseCaseSessionOne,
		authUseCaseRefreshOne,
		authUseCaseReplayID,
		authUseCaseFamilyTwo,
		authUseCaseSessionTwo,
	}}
	service, err := identity.NewAuthenticationService(
		identity.NewPostgreSQLAuthenticationStore(pool),
		identity.NewPasswordHasher(),
		ids,
		clock,
		identity.DefaultAuthenticationConfig(),
	)
	if err != nil {
		t.Fatalf("construct authentication service: %v", err)
	}

	// Session validation deliberately fails after the credential update has
	// run inside the transaction. Neither the verification timestamp nor the
	// bcrypt-to-Argon2id replacement may escape that rollback.
	_, err = service.Login(ctx, identity.LoginInput{
		Email:     user.Email,
		Password:  password,
		ClientIP:  "not-an-ip",
		UserAgent: "Kybern PostgreSQL authentication integration test",
	})
	if !errors.Is(err, identity.ErrAuthenticationUnavailable) {
		t.Fatalf("invalid-client Login() error = %v", err)
	}
	storedCredential, err := credentials.FindByID(ctx, credential.ID)
	if err != nil {
		t.Fatalf("reload credential after rolled-back login: %v", err)
	}
	if storedCredential.PasswordAlgorithm != identity.PasswordAlgorithmBcrypt ||
		storedCredential.LastVerifiedAt != nil ||
		storedCredential.UpdatedAt != credential.UpdatedAt {
		t.Fatalf("rolled-back credential changed = %+v", storedCredential)
	}
	assertAuthenticationSessionCount(t, ctx, pool, 0)

	clock.now = baseTime.Add(3 * time.Minute)
	login, err := service.Login(ctx, identity.LoginInput{
		Email:     " LOGIN@example.com ",
		Password:  password,
		ClientIP:  "192.0.2.20",
		UserAgent: "Kybern PostgreSQL authentication integration test",
	})
	if err != nil {
		t.Fatalf("Login() error = %v", err)
	}
	if login.User.ID != user.ID || !login.PasswordHashUpgraded ||
		!login.MustChangePassword || login.Session.Secret.Encoded() == "" ||
		login.Session.CSRFSecret.Encoded() == "" {
		t.Fatalf("Login() result = %+v", login)
	}
	storedCredential, err = credentials.FindByID(ctx, credential.ID)
	if err != nil {
		t.Fatalf("reload upgraded credential: %v", err)
	}
	if storedCredential.PasswordAlgorithm != identity.PasswordAlgorithmArgon2id ||
		storedCredential.LastVerifiedAt == nil ||
		!storedCredential.LastVerifiedAt.Equal(clock.now) {
		t.Fatalf("upgraded credential = %+v", storedCredential)
	}
	verification, err := identity.NewPasswordHasher().Verify(
		password,
		storedCredential.PasswordAlgorithm,
		storedCredential.PasswordHash,
	)
	if err != nil || !verification.Verified || verification.NeedsRehash {
		t.Fatalf("verify persisted Argon2id credential = %+v, %v", verification, err)
	}
	assertAuthenticationSessionCount(t, ctx, pool, 1)

	clock.now = baseTime.Add(13 * time.Minute)
	current, err := service.CurrentUser(ctx, login.Session.Secret.Encoded())
	if err != nil || current.User.ID != user.ID ||
		current.SessionID != login.Session.Session.ID {
		t.Fatalf("CurrentUser() = %+v, %v", current, err)
	}
	principal, err := service.VerifySession(ctx, login.Session.Secret.Encoded())
	if err != nil || principal.UserID != user.ID ||
		principal.SessionID != login.Session.Session.ID {
		t.Fatalf("VerifySession() = %+v, %v", principal, err)
	}

	clock.now = baseTime.Add(14 * time.Minute)
	refreshed, err := service.Refresh(ctx, identity.RefreshInput{
		SessionSecret: login.Session.Secret.Encoded(),
		ClientIP:      "192.0.2.21",
		UserAgent:     "Kybern refreshed integration session",
	})
	if err != nil {
		t.Fatalf("Refresh() error = %v", err)
	}
	if refreshed.Session.ID != identity.SessionID(authUseCaseRefreshOne) ||
		refreshed.Secret.Encoded() == login.Session.Secret.Encoded() {
		t.Fatalf("Refresh() result = %+v", refreshed)
	}
	_, err = service.VerifySession(ctx, login.Session.Secret.Encoded())
	if !errors.Is(err, identity.ErrInvalidSession) {
		t.Fatalf("superseded VerifySession() error = %v", err)
	}

	clock.now = baseTime.Add(15 * time.Minute)
	_, err = service.Refresh(ctx, identity.RefreshInput{
		SessionSecret: login.Session.Secret.Encoded(),
		ClientIP:      "192.0.2.99",
		UserAgent:     "simulated replay",
	})
	if !errors.Is(err, identity.ErrSessionReplayDetected) {
		t.Fatalf("replayed Refresh() error = %v", err)
	}
	_, err = service.VerifySession(ctx, refreshed.Secret.Encoded())
	if !errors.Is(err, identity.ErrInvalidSession) {
		t.Fatalf("replay-family VerifySession() error = %v", err)
	}

	clock.now = baseTime.Add(16 * time.Minute)
	secondLogin, err := service.Login(ctx, identity.LoginInput{
		Email: user.Email, Password: password, ClientIP: "192.0.2.20",
	})
	if err != nil {
		t.Fatalf("second Login() error = %v", err)
	}
	if secondLogin.PasswordHashUpgraded {
		t.Error("current Argon2id credential was upgraded again")
	}
	clock.now = baseTime.Add(17 * time.Minute)
	if err := service.Logout(ctx, secondLogin.Session.Secret.Encoded()); err != nil {
		t.Fatalf("Logout() error = %v", err)
	}
	if err := service.Logout(ctx, secondLogin.Session.Secret.Encoded()); err != nil {
		t.Fatalf("idempotent Logout() error = %v", err)
	}
	_, err = service.CurrentUser(ctx, secondLogin.Session.Secret.Encoded())
	if !errors.Is(err, identity.ErrInvalidSession) {
		t.Fatalf("logged-out CurrentUser() error = %v", err)
	}
}

func assertAuthenticationSessionCount(
	t *testing.T,
	ctx context.Context,
	db database.DBTX,
	want int,
) {
	t.Helper()
	var count int
	if err := db.QueryRow(ctx, `SELECT COUNT(*) FROM auth.sessions`).Scan(&count); err != nil {
		t.Fatalf("count authentication sessions: %v", err)
	}
	if count != want {
		t.Fatalf("authentication session count = %d, want %d", count, want)
	}
}
