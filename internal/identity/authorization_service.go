package identity

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
)

var ErrAuthorizationUnavailable = errors.New("identity authorization service is unavailable")

type PermissionStore interface {
	HasPermissionAt(
		ctx context.Context,
		userID UserID,
		permissionKey string,
		at time.Time,
	) (bool, error)
}

type AuthorizationClock interface {
	Now() time.Time
}

type utcAuthorizationClock struct{}

func (utcAuthorizationClock) Now() time.Time {
	return time.Now().UTC()
}

// AuthorizationService evaluates platform permissions at server-controlled
// time. It deliberately returns false for ordinary denials and preserves
// typed repository errors for missing subjects, unknown permission keys, and
// infrastructure failures.
type AuthorizationService struct {
	store PermissionStore
	clock AuthorizationClock
}

func NewAuthorizationService(
	store PermissionStore,
	clock AuthorizationClock,
) (*AuthorizationService, error) {
	if store == nil || clock == nil {
		return nil, ErrAuthorizationUnavailable
	}
	return &AuthorizationService{store: store, clock: clock}, nil
}

func NewPostgreSQLAuthorizationService(
	db database.DBTX,
) (*AuthorizationService, error) {
	if db == nil {
		return nil, ErrAuthorizationUnavailable
	}
	return NewAuthorizationService(NewAuthorizationRepository(db), utcAuthorizationClock{})
}

func (service *AuthorizationService) HasPermission(
	ctx context.Context,
	userID UserID,
	permissionKey string,
) (bool, error) {
	if service == nil || service.store == nil || service.clock == nil {
		return false, ErrAuthorizationUnavailable
	}
	at := service.clock.Now().UTC()
	if at.IsZero() {
		return false, fmt.Errorf("%w: authorization clock returned zero time", ErrAuthorizationUnavailable)
	}
	allowed, err := service.store.HasPermissionAt(ctx, userID, permissionKey, at)
	if err == nil {
		return allowed, nil
	}
	if errors.Is(err, ErrInvalidModel) || errors.Is(err, ErrUserNotFound) ||
		errors.Is(err, ErrPermissionNotFound) {
		return false, err
	}
	return false, fmt.Errorf(
		"%w: evaluate permission: %w",
		ErrAuthorizationUnavailable,
		err,
	)
}
