package identity_test

import (
	"context"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"golang.org/x/crypto/bcrypt"
)

const (
	argonPasswordUserID        identity.UserID       = "a1111111-1111-4111-8111-111111111111"
	argonPasswordCredentialID  identity.CredentialID = "a2222222-2222-4222-8222-222222222222"
	bcryptPasswordUserID       identity.UserID       = "b1111111-1111-4111-8111-111111111111"
	bcryptPasswordCredentialID identity.CredentialID = "b2222222-2222-4222-8222-222222222222"
)

func TestPasswordHasherAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(
		t,
		integration.WithMigrations(migrations.Files),
	)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	pool := testDatabase.OpenPool(t)
	users := identity.NewUserRepository(pool)
	credentials := identity.NewCredentialRepository(pool)
	hasher := identity.NewPasswordHasher()
	createdAt := time.Now().UTC().Truncate(time.Microsecond)

	argonUser := storePasswordTestUser(
		t,
		ctx,
		users,
		argonPasswordUserID,
		"argon@example.com",
		createdAt,
	)
	argonPassword := []byte("a long modern password 🔐")
	argonHash, err := hasher.Hash(argonPassword)
	if err != nil {
		t.Fatalf("hash Argon2id password: %v", err)
	}
	argonCredential := storePasswordTestCredential(
		t,
		ctx,
		credentials,
		argonPasswordCredentialID,
		argonUser.ID,
		identity.PasswordAlgorithmArgon2id,
		argonHash,
		createdAt,
	)
	assertStoredPasswordVerifies(
		t,
		ctx,
		credentials,
		hasher,
		argonCredential.ID,
		argonPassword,
		false,
	)

	bcryptUser := storePasswordTestUser(
		t,
		ctx,
		users,
		bcryptPasswordUserID,
		"bcrypt@example.com",
		createdAt,
	)
	bcryptPassword := []byte("legacy bcrypt password")
	encodedBcrypt, err := bcrypt.GenerateFromPassword(bcryptPassword, 10)
	if err != nil {
		t.Fatalf("generate bcrypt fixture: %v", err)
	}
	bcryptHash, err := identity.NewPasswordHash(string(encodedBcrypt))
	clear(encodedBcrypt)
	if err != nil {
		t.Fatalf("create bcrypt password hash: %v", err)
	}
	bcryptCredential := storePasswordTestCredential(
		t,
		ctx,
		credentials,
		bcryptPasswordCredentialID,
		bcryptUser.ID,
		identity.PasswordAlgorithmBcrypt,
		bcryptHash,
		createdAt,
	)
	assertStoredPasswordVerifies(
		t,
		ctx,
		credentials,
		hasher,
		bcryptCredential.ID,
		bcryptPassword,
		true,
	)

	replacement, err := hasher.Hash(bcryptPassword)
	if err != nil {
		t.Fatalf("hash bcrypt replacement: %v", err)
	}
	upgradedAt := bcryptCredential.UpdatedAt.Add(time.Minute)
	bcryptCredential.PasswordAlgorithm = identity.PasswordAlgorithmArgon2id
	bcryptCredential.PasswordHash = replacement
	bcryptCredential.LastVerifiedAt = &upgradedAt
	bcryptCredential.UpdatedAt = upgradedAt
	upgraded, err := credentials.Update(
		ctx,
		bcryptCredential,
		createdAt,
	)
	if err != nil {
		t.Fatalf("persist Argon2id replacement: %v", err)
	}
	if upgraded.PasswordAlgorithm != identity.PasswordAlgorithmArgon2id {
		t.Errorf("upgraded algorithm = %q", upgraded.PasswordAlgorithm)
	}
	assertStoredPasswordVerifies(
		t,
		ctx,
		credentials,
		hasher,
		upgraded.ID,
		bcryptPassword,
		false,
	)
}

func storePasswordTestUser(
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
		t.Fatalf("create password-test user: %v", err)
	}
	stored, err := repository.Create(ctx, user)
	if err != nil {
		t.Fatalf("store password-test user: %v", err)
	}
	return stored
}

func storePasswordTestCredential(
	t *testing.T,
	ctx context.Context,
	repository *identity.CredentialRepository,
	id identity.CredentialID,
	userID identity.UserID,
	algorithm identity.PasswordAlgorithm,
	hash identity.PasswordHash,
	createdAt time.Time,
) identity.Credential {
	t.Helper()
	credential, err := identity.NewPasswordCredential(
		identity.NewPasswordCredentialParams{
			ID:          id,
			UserID:      userID,
			Algorithm:   algorithm,
			EncodedHash: hash.Encoded(),
			CreatedAt:   createdAt,
		},
	)
	if err != nil {
		t.Fatalf("create password-test credential: %v", err)
	}
	stored, err := repository.Create(ctx, credential)
	if err != nil {
		t.Fatalf("store password-test credential: %v", err)
	}
	return stored
}

func assertStoredPasswordVerifies(
	t *testing.T,
	ctx context.Context,
	repository *identity.CredentialRepository,
	hasher *identity.PasswordHasher,
	id identity.CredentialID,
	password []byte,
	wantRehash bool,
) {
	t.Helper()
	stored, err := repository.FindByID(ctx, id)
	if err != nil {
		t.Fatalf("find stored password credential: %v", err)
	}
	verification, err := hasher.Verify(
		password,
		stored.PasswordAlgorithm,
		stored.PasswordHash,
	)
	if err != nil {
		t.Fatalf("verify stored password credential: %v", err)
	}
	if !verification.Verified || verification.NeedsRehash != wantRehash {
		t.Errorf(
			"stored password verification = %+v, want verified/rehash true/%t",
			verification,
			wantRehash,
		)
	}
}
