package auth

import (
	"context"
	"errors"
	"testing"

	"github.com/Kybern-Nexus/kybern-api/internal/identity"
)

const (
	testUserID    = "a1111111-1111-4111-8111-111111111111"
	testSessionID = "a2222222-2222-4222-8222-222222222222"
)

type identitySessionServiceStub struct {
	principal identity.AuthenticatedPrincipal
	err       error
	secret    string
	csrf      string
}

func (stub *identitySessionServiceStub) VerifyBrowserMutation(
	_ context.Context,
	rawSessionSecret string,
	rawCSRFSecret string,
) (identity.AuthenticatedPrincipal, error) {
	stub.secret = rawSessionSecret
	stub.csrf = rawCSRFSecret
	return stub.principal, stub.err
}

func (stub *identitySessionServiceStub) VerifySession(
	_ context.Context,
	rawSessionSecret string,
) (identity.AuthenticatedPrincipal, error) {
	stub.secret = rawSessionSecret
	return stub.principal, stub.err
}

func TestIdentitySessionVerifierMapsPrincipal(t *testing.T) {
	service := &identitySessionServiceStub{
		principal: identity.AuthenticatedPrincipal{
			UserID:    identity.UserID(testUserID),
			SessionID: identity.SessionID(testSessionID),
		},
	}
	verifier := NewIdentitySessionVerifier(service)

	principal, err := verifier.VerifySession(context.Background(), "opaque-secret")
	if err != nil {
		t.Fatalf("VerifySession() error = %v", err)
	}
	if principal.UserID != testUserID || principal.SessionID != testSessionID {
		t.Fatalf("VerifySession() principal = %+v", principal)
	}
	if service.secret != "opaque-secret" {
		t.Errorf("Identity received secret = %q", service.secret)
	}
}

func TestIdentitySessionVerifierMapsFailures(t *testing.T) {
	tests := []struct {
		name       string
		verifier   *IdentitySessionVerifier
		principal  identity.AuthenticatedPrincipal
		serviceErr error
		wantErr    error
	}{
		{
			name:     "unavailable adapter",
			verifier: NewIdentitySessionVerifier(nil),
			wantErr:  ErrSessionVerificationUnavailable,
		},
		{
			name:       "invalid session",
			serviceErr: identity.ErrInvalidSession,
			wantErr:    ErrInvalidSession,
		},
		{
			name:       "Identity unavailable",
			serviceErr: identity.ErrAuthenticationUnavailable,
			wantErr:    ErrSessionVerificationUnavailable,
		},
		{
			name: "invalid principal",
			principal: identity.AuthenticatedPrincipal{
				UserID:    identity.UserID("not-a-user-id"),
				SessionID: identity.SessionID(testSessionID),
			},
			wantErr: ErrSessionVerificationUnavailable,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			verifier := test.verifier
			if verifier == nil {
				verifier = NewIdentitySessionVerifier(&identitySessionServiceStub{
					principal: test.principal,
					err:       test.serviceErr,
				})
			}
			_, err := verifier.VerifySession(context.Background(), "opaque-secret")
			if !errors.Is(err, test.wantErr) {
				t.Fatalf("VerifySession() error = %v, want %v", err, test.wantErr)
			}
		})
	}
}

func TestPrincipalContextRoundTrip(t *testing.T) {
	want := Principal{UserID: testUserID, SessionID: testSessionID}
	ctx := WithPrincipal(context.Background(), want)
	got, ok := PrincipalFromContext(ctx)
	if !ok || got != want {
		t.Fatalf("PrincipalFromContext() = %+v, %t", got, ok)
	}
	if _, ok := PrincipalFromContext(context.Background()); ok {
		t.Fatal("empty context unexpectedly contains a principal")
	}
}
