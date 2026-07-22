package identity

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/jackc/pgx/v5"
)

const userProjection = `
    id::text,
    email,
    normalized_email,
    status,
    status_changed_at,
    email_verified_at,
    created_at,
    updated_at`

type UserRepository struct {
	db database.DBTX
}

func NewUserRepository(db database.DBTX) *UserRepository {
	return &UserRepository{db: db}
}

func (repository *UserRepository) Create(
	ctx context.Context,
	user User,
) (User, error) {
	if repository == nil || repository.db == nil {
		return User{}, ErrRepositoryUnavailable
	}
	if err := user.Validate(); err != nil {
		return User{}, err
	}

	stored, err := scanUser(repository.db.QueryRow(
		ctx,
		`INSERT INTO auth.users (
		    id,
		    email,
		    normalized_email,
		    status,
		    status_changed_at,
		    email_verified_at,
		    created_at,
		    updated_at
		 ) VALUES (
		    $1::uuid, $2, $3, $4, $5, $6, $7, $8
		 )
		 RETURNING `+userProjection,
		user.ID,
		user.Email,
		user.NormalizedEmail,
		user.Status,
		user.StatusChangedAt,
		user.EmailVerifiedAt,
		user.CreatedAt,
		user.UpdatedAt,
	))
	if err != nil {
		return User{}, mapUserWriteError("create identity user", err)
	}
	return stored, nil
}

func (repository *UserRepository) FindByID(
	ctx context.Context,
	id UserID,
) (User, error) {
	if repository == nil || repository.db == nil {
		return User{}, ErrRepositoryUnavailable
	}
	if err := validateUserID(id); err != nil {
		return User{}, err
	}

	user, err := scanUser(repository.db.QueryRow(
		ctx,
		`SELECT `+userProjection+`
		 FROM auth.users
		 WHERE id = $1::uuid`,
		id,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrUserNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("find identity user by ID: %w", err)
	}
	return user, nil
}

func (repository *UserRepository) FindByEmail(
	ctx context.Context,
	email string,
) (User, error) {
	if repository == nil || repository.db == nil {
		return User{}, ErrRepositoryUnavailable
	}
	normalizedEmail, err := NormalizeEmail(email)
	if err != nil {
		return User{}, err
	}

	user, err := scanUser(repository.db.QueryRow(
		ctx,
		`SELECT `+userProjection+`
		 FROM auth.users
		 WHERE normalized_email = $1`,
		normalizedEmail,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrUserNotFound
	}
	if err != nil {
		return User{}, fmt.Errorf("find identity user by email: %w", err)
	}
	return user, nil
}

func (repository *UserRepository) Update(
	ctx context.Context,
	user User,
	expectedUpdatedAt time.Time,
) (User, error) {
	if repository == nil || repository.db == nil {
		return User{}, ErrRepositoryUnavailable
	}
	if err := user.Validate(); err != nil {
		return User{}, err
	}
	if err := validateRepositoryUpdate(user.UpdatedAt, expectedUpdatedAt); err != nil {
		return User{}, err
	}

	stored, err := scanUser(repository.db.QueryRow(
		ctx,
		`UPDATE auth.users
		 SET
		    email = $2,
		    normalized_email = $3,
		    status = $4,
		    status_changed_at = $5,
		    email_verified_at = $6,
		    updated_at = $7
		 WHERE id = $1::uuid
		   AND updated_at = $8
		   AND created_at = $9
		 RETURNING `+userProjection,
		user.ID,
		user.Email,
		user.NormalizedEmail,
		user.Status,
		user.StatusChangedAt,
		user.EmailVerifiedAt,
		user.UpdatedAt,
		expectedUpdatedAt,
		user.CreatedAt,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrConcurrentRepositoryUpdate
	}
	if err != nil {
		return User{}, mapUserWriteError("update identity user", err)
	}
	return stored, nil
}
