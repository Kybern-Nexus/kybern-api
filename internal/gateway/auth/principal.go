package auth

import (
	"context"
	"errors"
)

var (
	ErrMissingSession = errors.New("session is missing")
	ErrInvalidSession = errors.New("session is invalid")
)

// Principal is the transport-safe identity propagated by the Gateway.
// Product-specific authorization data is loaded by the owning module.
type Principal struct {
	UserID    string
	SessionID string
}

// SessionVerifier is implemented by the Identity module's application adapter.
// The Gateway never reads Identity tables directly.
type SessionVerifier interface {
	VerifySession(ctx context.Context, rawToken string) (Principal, error)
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
