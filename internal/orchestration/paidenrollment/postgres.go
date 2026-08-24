package paidenrollment

import (
	"context"
	"errors"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
)

type Database interface {
	database.DBTX
	WithinTransaction(context.Context, func(database.Transaction) error) error
}

func NewPostgreSQLHandler(db Database) (*Handler, error) {
	return newPostgreSQLHandler(db, nil)
}

func NewPostgreSQLHandlerWithPolicy(db Database, policy InitialAccessPolicy) (*Handler, error) {
	if policy == nil {
		return nil, ErrPaidEnrollmentUnavailable
	}
	return newPostgreSQLHandler(db, policy)
}

func newPostgreSQLHandler(db Database, policy InitialAccessPolicy) (*Handler, error) {
	if db == nil {
		return nil, ErrPaidEnrollmentUnavailable
	}
	authorization, err := identity.NewPostgreSQLAuthorizationService(db)
	if err != nil {
		return nil, err
	}
	academyService, err := academy.NewPostgreSQLApplicationEnrollmentService(
		db,
		academyIdentityPort{
			users: identity.NewUserRepository(db), authorization: authorization,
		},
	)
	if err != nil {
		return nil, err
	}
	identityService, err := identity.NewPostgreSQLStudentProvisioningService(db)
	if err != nil {
		return nil, err
	}
	if policy != nil {
		return NewHandlerWithPolicy(academyService, identityService, policy)
	}
	return NewHandler(academyService, identityService)
}

type academyIdentityPort struct {
	users         *identity.UserRepository
	authorization *identity.AuthorizationService
}

func (port academyIdentityPort) IsEligibleApplicant(
	ctx context.Context,
	userID academy.UserID,
) (bool, error) {
	user, err := port.users.FindByID(ctx, identity.UserID(userID))
	if errors.Is(err, identity.ErrUserNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return user.Status == identity.UserStatusPending || user.Status == identity.UserStatusActive, nil
}

func (port academyIdentityPort) HasPermission(
	ctx context.Context,
	userID academy.UserID,
	permission string,
) (bool, error) {
	return port.authorization.HasPermission(ctx, identity.UserID(userID), permission)
}
