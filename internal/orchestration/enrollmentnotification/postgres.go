package enrollmentnotification

import (
	"context"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/notification"
)

type Database interface {
	database.DBTX
	WithinTransaction(context.Context, func(database.Transaction) error) error
}

func NewPostgreSQLHandler(db Database, sender notification.Sender) (*Handler, error) {
	if db == nil || sender == nil {
		return nil, ErrEnrollmentNotificationUnavailable
	}
	recovery, err := identity.NewPostgreSQLRecoveryService(
		db, identity.DefaultRecoveryConfig(),
	)
	if err != nil {
		return nil, err
	}
	return NewHandler(
		academy.NewPostgreSQLApplicationEnrollmentStore(db),
		&postgresIdentity{
			users: identity.NewUserRepository(db), recovery: recovery,
		},
		sender,
	)
}

type postgresIdentity struct {
	users    *identity.UserRepository
	recovery *identity.RecoveryService
}

func (service *postgresIdentity) FindUser(
	ctx context.Context,
	userID identity.UserID,
) (identity.User, error) {
	return service.users.FindByID(ctx, userID)
}

func (service *postgresIdentity) IssuePasswordSetup(
	ctx context.Context,
	email string,
) (*identity.PasswordSetupDelivery, error) {
	return service.recovery.RequestPasswordSetup(ctx, email)
}

func (service *postgresIdentity) RevokePasswordSetup(
	ctx context.Context,
	delivery identity.PasswordSetupDelivery,
	reason string,
) error {
	return service.recovery.RevokePasswordSetupDelivery(ctx, delivery, reason)
}
