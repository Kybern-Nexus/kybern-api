package identity

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestUserRepositoryCreateAndFind(t *testing.T) {
	user, err := NewUser(testUserID, "Admin@Example.com", testTime())
	if err != nil {
		t.Fatalf("NewUser() error = %v", err)
	}
	database := &repositoryDatabase{row: storedUserRow(user)}
	repository := NewUserRepository(database)

	created, err := repository.Create(context.Background(), user)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if created != user {
		t.Errorf("Create() = %+v, want %+v", created, user)
	}
	if !strings.Contains(database.query, "INSERT INTO auth.users") {
		t.Errorf("Create() query = %q", database.query)
	}
	if len(database.arguments) != 8 {
		t.Errorf("Create() argument count = %d, want 8", len(database.arguments))
	}

	database.row = storedUserRow(user)
	found, err := repository.FindByEmail(
		context.Background(),
		" ADMIN@example.COM ",
	)
	if err != nil {
		t.Fatalf("FindByEmail() error = %v", err)
	}
	if found.ID != user.ID || database.arguments[0] != user.NormalizedEmail {
		t.Errorf(
			"FindByEmail() user/argument = %q/%v",
			found.ID,
			database.arguments[0],
		)
	}
}

func TestCredentialRepositoryCreateAndFind(t *testing.T) {
	credential := testPasswordCredential(t, testTime())
	database := &repositoryDatabase{row: storedCredentialRow(credential)}
	repository := NewCredentialRepository(database)

	created, err := repository.Create(context.Background(), credential)
	if err != nil {
		t.Fatalf("Create() error = %v", err)
	}
	if created.ID != credential.ID ||
		created.PasswordHash.Encoded() != credential.PasswordHash.Encoded() {
		t.Errorf("Create() credential = %+v", created)
	}
	if !strings.Contains(database.query, "INSERT INTO auth.credentials") {
		t.Errorf("Create() query = %q", database.query)
	}
	if len(database.arguments) != 11 ||
		database.arguments[4] != credential.PasswordHash.Encoded() {
		t.Error("Create() did not bind the expected credential fields")
	}

	database.row = storedCredentialRow(credential)
	found, err := repository.FindActivePasswordByUserID(
		context.Background(),
		credential.UserID,
	)
	if err != nil {
		t.Fatalf("FindActivePasswordByUserID() error = %v", err)
	}
	if found.ID != credential.ID ||
		!strings.Contains(database.query, "status = 'active'") {
		t.Errorf("FindActivePasswordByUserID() = %+v", found)
	}
}

func TestRepositorySanitizesPostgreSQLErrors(t *testing.T) {
	secret := "$argon2id$sensitive-database-detail"
	database := &repositoryDatabase{row: repositoryRow{scan: func(...any) error {
		return &pgconn.PgError{
			Code:    "23514",
			Message: "credential check failed for " + secret,
			Detail:  "failing row contains " + secret,
		}
	}}}
	credential := testPasswordCredential(t, testTime())

	_, err := NewCredentialRepository(database).Create(
		context.Background(),
		credential,
	)
	if !errors.Is(err, ErrRepositoryFailure) {
		t.Fatalf("Create() error = %v, want ErrRepositoryFailure", err)
	}
	if strings.Contains(err.Error(), secret) {
		t.Errorf("Create() error leaked a credential value: %q", err)
	}
}

func TestRepositoriesMapNotFoundAndConflicts(t *testing.T) {
	ctx := context.Background()
	notFound := &repositoryDatabase{row: repositoryRow{scan: func(...any) error {
		return pgx.ErrNoRows
	}}}

	_, err := NewUserRepository(notFound).FindByID(ctx, testUserID)
	if !errors.Is(err, ErrUserNotFound) {
		t.Errorf("User FindByID() error = %v", err)
	}
	_, err = NewCredentialRepository(notFound).FindByID(ctx, testCredentialID)
	if !errors.Is(err, ErrCredentialNotFound) {
		t.Errorf("Credential FindByID() error = %v", err)
	}

	user, createErr := NewUser(testUserID, "admin@example.com", testTime())
	if createErr != nil {
		t.Fatalf("NewUser() error = %v", createErr)
	}
	duplicateEmail := &repositoryDatabase{row: repositoryRow{scan: func(...any) error {
		return &pgconn.PgError{
			Code:           "23505",
			ConstraintName: "users_normalized_email_key",
		}
	}}}
	_, err = NewUserRepository(duplicateEmail).Create(ctx, user)
	if !errors.Is(err, ErrEmailAlreadyExists) {
		t.Errorf("duplicate user error = %v", err)
	}

	credential := testPasswordCredential(t, testTime())
	duplicateCredential := &repositoryDatabase{row: repositoryRow{scan: func(...any) error {
		return &pgconn.PgError{
			Code:           "23505",
			ConstraintName: "uq_credentials_active_password_per_user",
		}
	}}}
	_, err = NewCredentialRepository(duplicateCredential).Create(ctx, credential)
	if !errors.Is(err, ErrActivePasswordCredentialExists) {
		t.Errorf("duplicate active credential error = %v", err)
	}
}

func TestRepositoriesRejectInvalidAndConcurrentUpdates(t *testing.T) {
	ctx := context.Background()
	user, err := NewUser(testUserID, "admin@example.com", testTime())
	if err != nil {
		t.Fatalf("NewUser() error = %v", err)
	}
	database := &repositoryDatabase{}

	_, err = NewUserRepository(database).Update(ctx, user, user.UpdatedAt)
	if !errors.Is(err, ErrInvalidModel) || database.queryCalls != 0 {
		t.Errorf("non-increasing user update error/calls = %v/%d", err, database.queryCalls)
	}

	expected := user.UpdatedAt
	user.UpdatedAt = expected.Add(time.Minute)
	database.row = repositoryRow{scan: func(...any) error { return pgx.ErrNoRows }}
	_, err = NewUserRepository(database).Update(ctx, user, expected)
	if !errors.Is(err, ErrConcurrentRepositoryUpdate) {
		t.Errorf("stale user update error = %v", err)
	}

	credential := testPasswordCredential(t, testTime())
	expected = credential.UpdatedAt
	credential.UpdatedAt = expected.Add(time.Minute)
	database.row = repositoryRow{scan: func(...any) error { return pgx.ErrNoRows }}
	_, err = NewCredentialRepository(database).Update(
		ctx,
		credential,
		expected,
	)
	if !errors.Is(err, ErrConcurrentRepositoryUpdate) {
		t.Errorf("stale credential update error = %v", err)
	}
}

func TestRepositoriesRequireDatabase(t *testing.T) {
	ctx := context.Background()
	_, userErr := NewUserRepository(nil).FindByID(ctx, testUserID)
	_, credentialErr := NewCredentialRepository(nil).FindByID(
		ctx,
		testCredentialID,
	)
	if !errors.Is(userErr, ErrRepositoryUnavailable) ||
		!errors.Is(credentialErr, ErrRepositoryUnavailable) {
		t.Errorf("nil database errors = %v/%v", userErr, credentialErr)
	}
}

func testPasswordCredential(t *testing.T, createdAt time.Time) Credential {
	t.Helper()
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
	return credential
}

func storedUserRow(user User) pgx.Row {
	return repositoryRow{scan: func(destinations ...any) error {
		*destinations[0].(*string) = string(user.ID)
		*destinations[1].(*string) = user.Email
		*destinations[2].(*string) = user.NormalizedEmail
		*destinations[3].(*string) = string(user.Status)
		*destinations[4].(*time.Time) = user.StatusChangedAt
		*destinations[5].(**time.Time) = user.EmailVerifiedAt
		*destinations[6].(*time.Time) = user.CreatedAt
		*destinations[7].(*time.Time) = user.UpdatedAt
		return nil
	}}
}

func storedCredentialRow(credential Credential) pgx.Row {
	return repositoryRow{scan: func(destinations ...any) error {
		*destinations[0].(*string) = string(credential.ID)
		*destinations[1].(*string) = string(credential.UserID)
		*destinations[2].(*string) = string(credential.Kind)
		*destinations[3].(*string) = string(credential.PasswordAlgorithm)
		*destinations[4].(*string) = credential.PasswordHash.Encoded()
		*destinations[5].(*string) = string(credential.Status)
		*destinations[6].(*bool) = credential.MustChangeAtNextLogin
		*destinations[7].(**time.Time) = credential.LastVerifiedAt
		*destinations[8].(**time.Time) = credential.RevokedAt
		*destinations[9].(*time.Time) = credential.CreatedAt
		*destinations[10].(*time.Time) = credential.UpdatedAt
		return nil
	}}
}

type repositoryRow struct {
	scan func(destinations ...any) error
}

func (row repositoryRow) Scan(destinations ...any) error {
	if row.scan == nil {
		return errors.New("repository row has no scan result")
	}
	return row.scan(destinations...)
}

type repositoryDatabase struct {
	row              pgx.Row
	query            string
	arguments        []any
	queryCalls       int
	transactionCalls int
}

func (store *repositoryDatabase) WithinTransaction(
	_ context.Context,
	_ func(tx database.Transaction) error,
) error {
	store.transactionCalls++
	return errors.New("unexpected transaction call")
}

func (*repositoryDatabase) Exec(
	context.Context,
	string,
	...any,
) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, errors.New("unexpected Exec call")
}

func (*repositoryDatabase) Query(
	context.Context,
	string,
	...any,
) (pgx.Rows, error) {
	return nil, errors.New("unexpected Query call")
}

func (database *repositoryDatabase) QueryRow(
	_ context.Context,
	query string,
	arguments ...any,
) pgx.Row {
	database.query = query
	database.arguments = arguments
	database.queryCalls++
	if database.row == nil {
		return repositoryRow{}
	}
	return database.row
}
