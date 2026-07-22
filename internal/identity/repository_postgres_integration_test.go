package identity_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

const (
	integrationUserID              identity.UserID       = "91111111-1111-4111-8111-111111111111"
	integrationDuplicateUserID     identity.UserID       = "91222222-2222-4222-8222-222222222222"
	integrationCredentialID        identity.CredentialID = "92111111-1111-4211-8211-111111111111"
	integrationDuplicateCredential identity.CredentialID = "92222222-2222-4222-8222-222222222222"
	transactionUserID              identity.UserID       = "93111111-1111-4311-8311-111111111111"
	transactionCredentialID        identity.CredentialID = "93222222-2222-4322-8322-222222222222"
)

func TestUserCredentialRepositoriesAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(
		t,
		integration.WithMigrations(migrations.Files),
	)

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	pool := testDatabase.OpenPool(t)
	users := identity.NewUserRepository(pool)
	credentials := identity.NewCredentialRepository(pool)
	createdAt := time.Now().UTC().Truncate(time.Microsecond)

	user := createIntegrationUser(
		t,
		ctx,
		users,
		integrationUserID,
		" Admin@Example.COM ",
		createdAt,
	)
	assertUserLookupAndConflict(t, ctx, users, user)
	user = assertUserUpdates(t, ctx, users, user)

	credential := createIntegrationCredential(
		t,
		ctx,
		credentials,
		integrationCredentialID,
		user.ID,
		createdAt,
	)
	assertCredentialLookupAndConflict(t, ctx, credentials, credential)
	assertCredentialUpdates(t, ctx, credentials, credential)
	assertRepositoryTransactionRollback(t, ctx, pool, createdAt)
}

func createIntegrationUser(
	t *testing.T,
	ctx context.Context,
	repository *identity.UserRepository,
	id identity.UserID,
	email string,
	createdAt time.Time,
) identity.User {
	t.Helper()
	user, err := identity.NewUser(id, email, createdAt)
	if err != nil {
		t.Fatalf("create user model: %v", err)
	}
	stored, err := repository.Create(ctx, user)
	if err != nil {
		t.Fatalf("store user: %v", err)
	}
	normalizedEmail, err := identity.NormalizeEmail(email)
	if err != nil {
		t.Fatalf("normalize stored user fixture email: %v", err)
	}
	if stored.Email != strings.TrimSpace(email) ||
		stored.NormalizedEmail != normalizedEmail ||
		stored.Status != identity.UserStatusPending {
		t.Errorf("stored user = %+v", stored)
	}
	return stored
}

func assertUserLookupAndConflict(
	t *testing.T,
	ctx context.Context,
	repository *identity.UserRepository,
	user identity.User,
) {
	t.Helper()
	byID, err := repository.FindByID(ctx, user.ID)
	if err != nil {
		t.Fatalf("find user by ID: %v", err)
	}
	byEmail, err := repository.FindByEmail(ctx, " ADMIN@example.com ")
	if err != nil {
		t.Fatalf("find user by normalized email: %v", err)
	}
	if byID.ID != user.ID || byEmail.ID != user.ID {
		t.Errorf("user lookup IDs = %q/%q, want %q", byID.ID, byEmail.ID, user.ID)
	}

	duplicate, err := identity.NewUser(
		integrationDuplicateUserID,
		"admin@example.com",
		user.CreatedAt,
	)
	if err != nil {
		t.Fatalf("create duplicate user model: %v", err)
	}
	_, err = repository.Create(ctx, duplicate)
	if !errors.Is(err, identity.ErrEmailAlreadyExists) {
		t.Errorf("duplicate normalized email error = %v", err)
	}

	_, err = repository.FindByID(ctx, integrationDuplicateUserID)
	if !errors.Is(err, identity.ErrUserNotFound) {
		t.Errorf("missing user error = %v", err)
	}
}

func assertUserUpdates(
	t *testing.T,
	ctx context.Context,
	repository *identity.UserRepository,
	user identity.User,
) identity.User {
	t.Helper()
	stale := user
	activatedAt := user.UpdatedAt.Add(time.Minute)
	user.Status = identity.UserStatusActive
	user.StatusChangedAt = activatedAt
	user.EmailVerifiedAt = &activatedAt
	user.UpdatedAt = activatedAt

	updated, err := repository.Update(ctx, user, stale.UpdatedAt)
	if err != nil {
		t.Fatalf("activate user: %v", err)
	}
	if !updated.CanAuthenticate() ||
		updated.EmailVerifiedAt == nil ||
		!updated.EmailVerifiedAt.Equal(activatedAt) {
		t.Errorf("activated user = %+v", updated)
	}

	staleAt := activatedAt.Add(time.Minute)
	stale.Status = identity.UserStatusSuspended
	stale.StatusChangedAt = staleAt
	stale.UpdatedAt = staleAt
	_, err = repository.Update(ctx, stale, stale.CreatedAt)
	if !errors.Is(err, identity.ErrConcurrentRepositoryUpdate) {
		t.Errorf("stale user update error = %v", err)
	}
	return updated
}

func createIntegrationCredential(
	t *testing.T,
	ctx context.Context,
	repository *identity.CredentialRepository,
	id identity.CredentialID,
	userID identity.UserID,
	createdAt time.Time,
) identity.Credential {
	t.Helper()
	credential, err := identity.NewPasswordCredential(
		identity.NewPasswordCredentialParams{
			ID:                    id,
			UserID:                userID,
			Algorithm:             identity.PasswordAlgorithmArgon2id,
			EncodedHash:           "$argon2id$v=19$m=19456,t=2,p=1$c2FsdA$aGFzaA",
			MustChangeAtNextLogin: true,
			CreatedAt:             createdAt,
		},
	)
	if err != nil {
		t.Fatalf("create credential model: %v", err)
	}
	stored, err := repository.Create(ctx, credential)
	if err != nil {
		t.Fatalf("store credential: %v", err)
	}
	if !stored.IsActive() ||
		!stored.MustChangeAtNextLogin ||
		stored.PasswordHash.Encoded() != credential.PasswordHash.Encoded() {
		t.Errorf("stored credential = %+v", stored)
	}
	return stored
}

func assertCredentialLookupAndConflict(
	t *testing.T,
	ctx context.Context,
	repository *identity.CredentialRepository,
	credential identity.Credential,
) {
	t.Helper()
	byID, err := repository.FindByID(ctx, credential.ID)
	if err != nil {
		t.Fatalf("find credential by ID: %v", err)
	}
	active, err := repository.FindActivePasswordByUserID(ctx, credential.UserID)
	if err != nil {
		t.Fatalf("find active password credential: %v", err)
	}
	if byID.ID != credential.ID || active.ID != credential.ID {
		t.Errorf(
			"credential lookup IDs = %q/%q, want %q",
			byID.ID,
			active.ID,
			credential.ID,
		)
	}

	duplicate, err := identity.NewPasswordCredential(
		identity.NewPasswordCredentialParams{
			ID:          integrationDuplicateCredential,
			UserID:      credential.UserID,
			Algorithm:   identity.PasswordAlgorithmBcrypt,
			EncodedHash: "$2a$10$012345678901234567890u012345678901234567890123456789012",
			CreatedAt:   credential.CreatedAt,
		},
	)
	if err != nil {
		t.Fatalf("create duplicate credential model: %v", err)
	}
	_, err = repository.Create(ctx, duplicate)
	if !errors.Is(err, identity.ErrActivePasswordCredentialExists) {
		t.Errorf("duplicate active password error = %v", err)
	}

	missingUserCredential, err := identity.NewPasswordCredential(
		identity.NewPasswordCredentialParams{
			ID:          integrationDuplicateCredential,
			UserID:      integrationDuplicateUserID,
			Algorithm:   identity.PasswordAlgorithmArgon2id,
			EncodedHash: "$argon2id$v=19$m=19456,t=2,p=1$bWlzc2luZw$aGFzaA",
			CreatedAt:   credential.CreatedAt,
		},
	)
	if err != nil {
		t.Fatalf("create missing-user credential model: %v", err)
	}
	_, err = repository.Create(ctx, missingUserCredential)
	if !errors.Is(err, identity.ErrUserNotFound) {
		t.Errorf("missing credential user error = %v", err)
	}
}

func assertCredentialUpdates(
	t *testing.T,
	ctx context.Context,
	repository *identity.CredentialRepository,
	credential identity.Credential,
) {
	t.Helper()
	stale := credential
	verifiedAt := credential.UpdatedAt.Add(2 * time.Minute)
	credential.LastVerifiedAt = &verifiedAt
	credential.MustChangeAtNextLogin = false
	credential.UpdatedAt = verifiedAt
	verified, err := repository.Update(ctx, credential, stale.UpdatedAt)
	if err != nil {
		t.Fatalf("record credential verification: %v", err)
	}
	if verified.LastVerifiedAt == nil ||
		!verified.LastVerifiedAt.Equal(verifiedAt) ||
		verified.MustChangeAtNextLogin {
		t.Errorf("verified credential = %+v", verified)
	}

	stale.UpdatedAt = verifiedAt.Add(time.Minute)
	_, err = repository.Update(ctx, stale, stale.CreatedAt)
	if !errors.Is(err, identity.ErrConcurrentRepositoryUpdate) {
		t.Errorf("stale credential update error = %v", err)
	}

	revokedAt := verifiedAt.Add(2 * time.Minute)
	verified.Status = identity.CredentialStatusRevoked
	verified.RevokedAt = &revokedAt
	verified.UpdatedAt = revokedAt
	revoked, err := repository.Update(ctx, verified, credential.UpdatedAt)
	if err != nil {
		t.Fatalf("revoke credential: %v", err)
	}
	if revoked.IsActive() || revoked.RevokedAt == nil {
		t.Errorf("revoked credential = %+v", revoked)
	}
	_, err = repository.FindActivePasswordByUserID(ctx, credential.UserID)
	if !errors.Is(err, identity.ErrCredentialNotFound) {
		t.Errorf("active credential after revocation error = %v", err)
	}
	found, err := repository.FindByID(ctx, credential.ID)
	if err != nil || found.Status != identity.CredentialStatusRevoked {
		t.Errorf("find revoked credential = %+v, %v", found, err)
	}
}

func assertRepositoryTransactionRollback(
	t *testing.T,
	ctx context.Context,
	pool *database.Pool,
	createdAt time.Time,
) {
	t.Helper()
	rollback := errors.New("rollback identity write")
	err := pool.WithinTransaction(ctx, func(tx database.Transaction) error {
		users := identity.NewUserRepository(tx)
		credentials := identity.NewCredentialRepository(tx)
		user := createIntegrationUser(
			t,
			ctx,
			users,
			transactionUserID,
			"transaction@example.com",
			createdAt,
		)
		createIntegrationCredential(
			t,
			ctx,
			credentials,
			transactionCredentialID,
			user.ID,
			createdAt,
		)
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatalf("transaction rollback error = %v", err)
	}

	_, err = identity.NewUserRepository(pool).FindByID(ctx, transactionUserID)
	if !errors.Is(err, identity.ErrUserNotFound) {
		t.Errorf("rolled-back user error = %v", err)
	}
	_, err = identity.NewCredentialRepository(pool).FindByID(
		ctx,
		transactionCredentialID,
	)
	if !errors.Is(err, identity.ErrCredentialNotFound) {
		t.Errorf("rolled-back credential error = %v", err)
	}
}
