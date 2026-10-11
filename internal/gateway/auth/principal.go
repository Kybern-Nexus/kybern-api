package auth

import (
	"context"
	"errors"

	"github.com/google/uuid"
)

var (
	ErrMissingSession                 = errors.New("session is missing")
	ErrInvalidSession                 = errors.New("session is invalid")
	ErrInvalidCSRF                    = errors.New("CSRF token is invalid")
	ErrSessionVerificationUnavailable = errors.New(
		"session verification is unavailable",
	)
)

// Principal is the transport-safe identity propagated by the Gateway.
// Product-specific authorization data is loaded by the owning module.
type Principal struct {
	UserID             string
	SessionID          string
	MustChangePassword bool
}

// Valid reports whether both identifiers are canonical UUIDs. Middleware uses
// this as a defensive check even when a different SessionVerifier adapter is
// supplied.
func (principal Principal) Valid() bool {
	return canonicalUUID(principal.UserID) && canonicalUUID(principal.SessionID)
}

// SessionVerifier is implemented by the Identity module's application adapter.
// The Gateway never reads Identity tables directly.
type SessionVerifier interface {
	VerifySession(ctx context.Context, rawSessionSecret string) (Principal, error)
	VerifyBrowserMutation(
		ctx context.Context,
		rawSessionSecret string,
		rawCSRFSecret string,
	) (Principal, error)
}

type contextKey string

const principalKey contextKey = "principal"

func WithPrincipal(ctx context.Context, principal Principal) context.Context {
	return context.WithValue(ctx, principalKey, principal)
}

func PrincipalFromContext(ctx context.Context) (Principal, bool) {
	principal, ok := ctx.Value(principalKey).(Principal)
	return principal, ok
}

func canonicalUUID(value string) bool {
	parsed, err := uuid.Parse(value)
	return err == nil && parsed.String() == value
}
