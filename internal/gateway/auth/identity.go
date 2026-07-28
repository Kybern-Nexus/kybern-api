package auth

import (
	"context"
	"errors"
	"fmt"

	"github.com/Kybern-Nexus/kybern-api/internal/identity"
)

// IdentitySessionService is the narrow Identity application capability used
// by the Gateway adapter. It deliberately excludes repositories and other
// authentication use cases.
type IdentitySessionService interface {
	VerifySession(
		ctx context.Context,
		rawSessionSecret string,
	) (identity.AuthenticatedPrincipal, error)
}

// IdentitySessionVerifier adapts Identity's application result and errors to
// the transport-safe contract owned by the Gateway.
type IdentitySessionVerifier struct {
	service IdentitySessionService
}

func NewIdentitySessionVerifier(
	service IdentitySessionService,
) *IdentitySessionVerifier {
	return &IdentitySessionVerifier{service: service}
}

func (verifier *IdentitySessionVerifier) VerifySession(
	ctx context.Context,
	rawSessionSecret string,
) (Principal, error) {
	if verifier == nil || verifier.service == nil {
		return Principal{}, ErrSessionVerificationUnavailable
	}

	verified, err := verifier.service.VerifySession(ctx, rawSessionSecret)
	if errors.Is(err, identity.ErrInvalidSession) {
		return Principal{}, ErrInvalidSession
	}
	if err != nil {
		return Principal{}, fmt.Errorf(
			"%w: identity verification: %w",
			ErrSessionVerificationUnavailable,
			err,
		)
	}

	principal := Principal{
		UserID:    string(verified.UserID),
		SessionID: string(verified.SessionID),
	}
	if !principal.Valid() {
		return Principal{}, fmt.Errorf(
			"%w: Identity returned an invalid principal",
			ErrSessionVerificationUnavailable,
		)
	}
	return principal, nil
}
