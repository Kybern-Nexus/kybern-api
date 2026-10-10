package httpapi

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	gatewayauth "github.com/Kybern-Nexus/kybern-api/internal/gateway/auth"
)

const (
	sessionMiddlewareUserID    = "c1111111-1111-4111-8111-111111111111"
	sessionMiddlewareSessionID = "c2222222-2222-4222-8222-222222222222"
)

type sessionVerifierStub struct {
	principal gatewayauth.Principal
	err       error
	secret    string
	calls     int
	csrf      string
}

func (stub *sessionVerifierStub) VerifyBrowserMutation(
	_ context.Context,
	rawSessionSecret string,
	rawCSRFSecret string,
) (gatewayauth.Principal, error) {
	stub.calls++
	stub.secret = rawSessionSecret
	stub.csrf = rawCSRFSecret
	return stub.principal, stub.err
}

func (stub *sessionVerifierStub) VerifySession(
	_ context.Context,
	rawSessionSecret string,
) (gatewayauth.Principal, error) {
	stub.calls++
	stub.secret = rawSessionSecret
	return stub.principal, stub.err
}

func TestSessionMiddlewarePropagatesVerifiedPrincipal(t *testing.T) {
	var logs bytes.Buffer
	verifier := &sessionVerifierStub{principal: gatewayauth.Principal{
		UserID:    sessionMiddlewareUserID,
		SessionID: sessionMiddlewareSessionID,
	}}
	middleware := newTestSessionMiddleware(t, &logs, verifier)
	securityTelemetry := &identitySecurityTelemetryStub{}
	middleware.securityTelemetry = securityTelemetry
	handler := middleware.Require(http.HandlerFunc(func(
		w http.ResponseWriter,
		r *http.Request,
	) {
		principal, ok := gatewayauth.PrincipalFromContext(r.Context())
		if !ok || principal != verifier.principal {
			t.Errorf("request principal = %+v, %t", principal, ok)
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	recorder := httptest.NewRecorder()
	request := sessionMiddlewareRequest()
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusNoContent)
	}
	if verifier.calls != 1 || verifier.secret != testSessionSecret {
		t.Fatalf("verifier calls = %d, secret = %q", verifier.calls, verifier.secret)
	}
	if got := recorder.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q", got)
	}
	if got := recorder.Header().Values("Vary"); len(got) != 1 || got[0] != "Cookie" {
		t.Errorf("Vary = %v", got)
	}
	if logs.Len() != 0 {
		t.Errorf("successful authentication logs = %s", logs.String())
	}
	if securityTelemetry.operation != "session_verify" ||
		securityTelemetry.outcome != "success" ||
		securityTelemetry.reason != "authenticated" {
		t.Errorf("session security metric = %+v", securityTelemetry)
	}
}

func TestSessionMiddlewareRejectsMissingMalformedAndInvalidSessions(t *testing.T) {
	tests := []struct {
		name             string
		request          func() *http.Request
		verifierErr      error
		wantVerifierCall bool
		wantCleared      bool
	}{
		{
			name:    "missing cookie",
			request: func() *http.Request { return httptest.NewRequest(http.MethodGet, "/protected", nil) },
		},
		{
			name: "malformed cookie",
			request: func() *http.Request {
				r := httptest.NewRequest(http.MethodGet, "/protected", nil)
				r.AddCookie(&http.Cookie{Name: DefaultLocalSessionCookieName, Value: "malformed"})
				return r
			},
			wantCleared: true,
		},
		{
			name:             "invalid durable session",
			request:          sessionMiddlewareRequest,
			verifierErr:      gatewayauth.ErrInvalidSession,
			wantVerifierCall: true,
			wantCleared:      true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var logs bytes.Buffer
			verifier := &sessionVerifierStub{err: test.verifierErr}
			middleware := newTestSessionMiddleware(t, &logs, verifier)
			called := false
			handler := middleware.Require(http.HandlerFunc(func(
				http.ResponseWriter,
				*http.Request,
			) {
				called = true
			}))

			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, test.request())

			assertJSONResponse(
				t,
				recorder,
				http.StatusUnauthorized,
				"{\"error\":{\"code\":\"AUTHENTICATION_REQUIRED\",\"message\":\"Authentication is required.\"}}\n",
			)
			if called {
				t.Error("protected handler was called")
			}
			if got := verifier.calls > 0; got != test.wantVerifierCall {
				t.Errorf("verifier called = %t, want %t", got, test.wantVerifierCall)
			}
			if got := recorder.Header().Get("Set-Cookie") != ""; got != test.wantCleared {
				t.Errorf("cookie cleared = %t, want %t", got, test.wantCleared)
			}
		})
	}
}

func TestSessionMiddlewareOptionalMutationAllowsGuestAndAuthenticatesCookie(t *testing.T) {
	verifier := &sessionVerifierStub{principal: gatewayauth.Principal{
		UserID: sessionMiddlewareUserID, SessionID: sessionMiddlewareSessionID,
	}}
	middleware := newTestSessionMiddleware(t, &bytes.Buffer{}, verifier)
	var authenticated []bool
	handler := middleware.OptionalMutation(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, ok := gatewayauth.PrincipalFromContext(r.Context())
		authenticated = append(authenticated, ok)
		w.WriteHeader(http.StatusNoContent)
	}))

	guest := httptest.NewRecorder()
	handler.ServeHTTP(guest, httptest.NewRequest(http.MethodPost, "/optional", nil))
	if guest.Code != http.StatusNoContent || verifier.calls != 0 {
		t.Fatalf("guest status=%d verifier calls=%d", guest.Code, verifier.calls)
	}

	request := sessionMiddlewareRequest()
	request.Method = http.MethodPost
	request.Header.Set("Origin", "http://localhost:3000")
	request.Header.Set(CSRFHeaderName, testCSRFSecret)
	authenticatedResponse := httptest.NewRecorder()
	handler.ServeHTTP(authenticatedResponse, request)
	if authenticatedResponse.Code != http.StatusNoContent || verifier.calls != 1 || verifier.csrf != testCSRFSecret {
		t.Fatalf("authenticated status=%d verifier=%+v", authenticatedResponse.Code, verifier)
	}
	if len(authenticated) != 2 || authenticated[0] || !authenticated[1] {
		t.Fatalf("authenticated observations = %v", authenticated)
	}
}

func TestSessionMiddlewareOptionalMutationRejectsMalformedCookie(t *testing.T) {
	middleware := newTestSessionMiddleware(t, &bytes.Buffer{}, &sessionVerifierStub{})
	request := httptest.NewRequest(http.MethodPost, "/optional", nil)
	request.AddCookie(&http.Cookie{Name: DefaultLocalSessionCookieName, Value: "malformed"})
	recorder := httptest.NewRecorder()
	middleware.OptionalMutation(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Fatal("optional handler called with malformed credential")
	})).ServeHTTP(recorder, request)
	if recorder.Code != http.StatusUnauthorized || recorder.Header().Get("Set-Cookie") == "" {
		t.Fatalf("status=%d Set-Cookie=%q body=%s", recorder.Code, recorder.Header().Get("Set-Cookie"), recorder.Body.String())
	}
}

func TestSessionMiddlewareFailsClosedWithoutLeakingSecret(t *testing.T) {
	tests := []struct {
		name      string
		principal gatewayauth.Principal
		err       error
	}{
		{
			name: "verification unavailable",
			err:  gatewayauth.ErrSessionVerificationUnavailable,
		},
		{
			name: "invalid adapter principal",
			principal: gatewayauth.Principal{
				UserID:    "not-a-user-id",
				SessionID: sessionMiddlewareSessionID,
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var logs bytes.Buffer
			middleware := newTestSessionMiddleware(t, &logs, &sessionVerifierStub{
				principal: test.principal,
				err:       test.err,
			})
			recorder := httptest.NewRecorder()
			middleware.Require(http.HandlerFunc(func(
				http.ResponseWriter,
				*http.Request,
			) {
				t.Fatal("protected handler was called")
			})).ServeHTTP(recorder, sessionMiddlewareRequest())

			assertJSONResponse(
				t,
				recorder,
				http.StatusServiceUnavailable,
				"{\"error\":{\"code\":\"AUTHENTICATION_UNAVAILABLE\",\"message\":\"Authentication is temporarily unavailable.\"}}\n",
			)
			if recorder.Header().Get("Set-Cookie") != "" {
				t.Error("session cookie was cleared during an availability failure")
			}
			if !strings.Contains(logs.String(), "session authentication unavailable") {
				t.Errorf("availability log = %s", logs.String())
			}
			if strings.Contains(logs.String(), testSessionSecret) {
				t.Errorf("availability log contains the raw session secret: %s", logs.String())
			}
		})
	}
}

func TestNewSessionMiddlewareValidatesDependencies(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	policy, err := testBrowserPolicy()
	if err != nil {
		t.Fatalf("testBrowserPolicy() error = %v", err)
	}
	verifier := &sessionVerifierStub{}
	tests := []struct {
		name     string
		logger   *slog.Logger
		policy   *BrowserPolicy
		verifier gatewayauth.SessionVerifier
	}{
		{name: "missing logger", policy: policy, verifier: verifier},
		{name: "missing policy", logger: logger, verifier: verifier},
		{name: "missing verifier", logger: logger, policy: policy},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := NewSessionMiddleware(test.logger, test.policy, test.verifier)
			if !errors.Is(err, ErrInvalidSessionMiddleware) {
				t.Fatalf("NewSessionMiddleware() error = %v", err)
			}
		})
	}
}

func newTestSessionMiddleware(
	t *testing.T,
	logs *bytes.Buffer,
	verifier gatewayauth.SessionVerifier,
) *SessionMiddleware {
	t.Helper()
	policy, err := testBrowserPolicy()
	if err != nil {
		t.Fatalf("testBrowserPolicy() error = %v", err)
	}
	middleware, err := NewSessionMiddleware(
		slog.New(slog.NewTextHandler(logs, nil)),
		policy,
		verifier,
	)
	if err != nil {
		t.Fatalf("NewSessionMiddleware() error = %v", err)
	}
	return middleware
}

func testBrowserPolicy() (*BrowserPolicy, error) {
	return NewBrowserPolicy(BrowserPolicyConfig{
		Environment:    "test",
		SessionCookie:  DefaultLocalSessionCookieName,
		SecureCookie:   false,
		SameSite:       "Lax",
		TrustedOrigins: []string{"http://localhost:3000"},
	})
}

func sessionMiddlewareRequest() *http.Request {
	request := httptest.NewRequest(http.MethodGet, "/protected", nil)
	request.AddCookie(&http.Cookie{
		Name:  DefaultLocalSessionCookieName,
		Value: testSessionSecret,
	})
	return request
}

func TestTemporaryPasswordGatePreservesOnlySessionLifecycle(t *testing.T) {
	for _, tc := range []struct {
		name                string
		mutation, lifecycle bool
	}{
		{"product read", false, false}, {"product mutation", true, false},
		{"session inspection", false, true}, {"password replacement and logout", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			verifier := &sessionVerifierStub{principal: gatewayauth.Principal{UserID: sessionMiddlewareUserID, SessionID: sessionMiddlewareSessionID, MustChangePassword: true}}
			middleware := newTestSessionMiddleware(t, &logs, verifier)
			called := false
			next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { called = true; w.WriteHeader(http.StatusNoContent) })
			var handler http.Handler
			if tc.lifecycle {
				if tc.mutation {
					handler = middleware.RequireSessionLifecycleMutation(next)
				} else {
					handler = middleware.RequireSessionLifecycle(next)
				}
			} else {
				if tc.mutation {
					handler = middleware.RequireMutation(next)
				} else {
					handler = middleware.Require(next)
				}
			}
			request := sessionMiddlewareRequest()
			request.Header.Set("Origin", "http://localhost:3000")
			request.Header.Set(CSRFHeaderName, testCSRFSecret)
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			if tc.lifecycle {
				if !called || recorder.Code != http.StatusNoContent {
					t.Fatalf("lifecycle rejected: %d", recorder.Code)
				}
			} else {
				if called || recorder.Code != http.StatusForbidden || !strings.Contains(recorder.Body.String(), "PASSWORD_CHANGE_REQUIRED") {
					t.Fatalf("product restriction missing: %d", recorder.Code)
				}
				if len(recorder.Result().Cookies()) != 0 {
					t.Fatal("restricted session cookie must remain available for password replacement")
				}
			}
		})
	}
}
