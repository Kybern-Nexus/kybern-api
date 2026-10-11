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
	VerifyBrowserMutation(
		ctx context.Context,
		rawSessionSecret string,
		rawCSRFSecret string,
	) (identity.AuthenticatedPrincipal, error)
}

func (verifier *IdentitySessionVerifier) VerifyBrowserMutation(
	ctx context.Context,
	rawSessionSecret string,
	rawCSRFSecret string,
) (Principal, error) {
	if verifier == nil || verifier.service == nil {
		return Principal{}, ErrSessionVerificationUnavailable
	}
	verified, err := verifier.service.VerifyBrowserMutation(
		ctx,
		rawSessionSecret,
		rawCSRFSecret,
	)
	return verifier.mapPrincipal(verified, err)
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
	return verifier.mapPrincipal(verified, err)
}

func (verifier *IdentitySessionVerifier) mapPrincipal(
	verified identity.AuthenticatedPrincipal,
	err error,
) (Principal, error) {
	if errors.Is(err, identity.ErrInvalidSession) {
		return Principal{}, ErrInvalidSession
	}
	if errors.Is(err, identity.ErrInvalidCSRF) {
		return Principal{}, ErrInvalidCSRF
	}
	if err != nil {
		return Principal{}, fmt.Errorf(
			"%w: identity verification: %w",
			ErrSessionVerificationUnavailable,
			err,
		)
	}

	principal := Principal{
		UserID:             string(verified.UserID),
		SessionID:          string(verified.SessionID),
		MustChangePassword: verified.MustChangePassword,
	}
	if !principal.Valid() {
		return Principal{}, fmt.Errorf(
			"%w: Identity returned an invalid principal",
			ErrSessionVerificationUnavailable,
		)
	}
	return principal, nil
}
