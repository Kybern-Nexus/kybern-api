package httpapi

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	gatewayauth "github.com/Kybern-Nexus/kybern-api/internal/gateway/auth"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
)

type authenticationUseCasesStub struct {
	loginResult   identity.LoginResult
	refreshResult identity.CreatedSession
	err           error
	logins        int
	refreshes     int
	clientIP      string
}

func (stub *authenticationUseCasesStub) Login(_ context.Context, input identity.LoginInput) (identity.LoginResult, error) {
	stub.logins++
	stub.clientIP = input.ClientIP
	return stub.loginResult, stub.err
}
func (stub *authenticationUseCasesStub) Refresh(_ context.Context, input identity.RefreshInput) (identity.CreatedSession, error) {
	stub.refreshes++
	stub.clientIP = input.ClientIP
	return stub.refreshResult, stub.err
}
func (stub *authenticationUseCasesStub) Logout(context.Context, string) error { return stub.err }
func (stub *authenticationUseCasesStub) CurrentUser(context.Context, string) (identity.CurrentUserResult, error) {
	return identity.CurrentUserResult{}, stub.err
}
func (stub *authenticationUseCasesStub) ChangeFirstLoginPassword(context.Context, identity.FirstLoginPasswordChangeInput) (identity.FirstLoginPasswordChangeResult, error) {
	return identity.FirstLoginPasswordChangeResult{}, stub.err
}

type invitationUseCasesStub struct{}

type identitySecurityTelemetryStub struct {
	operation string
	outcome   string
	reason    string
}

func (stub *identitySecurityTelemetryStub) RecordIdentitySecurity(
	_ context.Context,
	operation string,
	outcome string,
	reason string,
) {
	stub.operation = operation
	stub.outcome = outcome
	stub.reason = reason
}

func (*invitationUseCasesStub) Issue(context.Context, identity.IssueInvitationInput) (identity.CreatedInvitation, error) {
	return identity.CreatedInvitation{}, nil
}
func (*invitationUseCasesStub) Accept(context.Context, identity.AcceptInvitationInput) (identity.User, error) {
	return identity.User{}, nil
}
func (*invitationUseCasesStub) Revoke(context.Context, identity.RevokeInvitationInput) error {
	return nil
}

type recoveryUseCasesStub struct {
	passwordDelivery *identity.PasswordResetDelivery
	requests         int
	setupToken       string
	setupPassword    string
	setupCalls       int
	setupErr         error
}

func (stub *recoveryUseCasesStub) RequestPasswordReset(context.Context, string) (*identity.PasswordResetDelivery, error) {
	stub.requests++
	return stub.passwordDelivery, nil
}
func (*recoveryUseCasesStub) ResetPassword(context.Context, string, []byte) (identity.PasswordResetCompletion, error) {
	return identity.PasswordResetCompletion{}, nil
}
func (stub *recoveryUseCasesStub) SetupPassword(_ context.Context, token string, password []byte) (identity.PasswordSetupCompletion, error) {
	stub.setupToken = token
	stub.setupPassword = string(password)
	stub.setupCalls++
	return identity.PasswordSetupCompletion{}, stub.setupErr
}
func (*recoveryUseCasesStub) RequestEmailVerification(context.Context, string) (*identity.EmailVerificationDelivery, error) {
	return nil, nil
}
func (*recoveryUseCasesStub) VerifyEmail(context.Context, string) (identity.User, error) {
	return identity.User{}, nil
}

type identityDeliveryStub struct {
	readyErr      error
	passwordReset int
}

func (stub *identityDeliveryStub) Ready(context.Context) error { return stub.readyErr }
func (*identityDeliveryStub) DeliverInvitation(context.Context, identity.CreatedInvitation) error {
	return nil
}
func (stub *identityDeliveryStub) DeliverPasswordReset(context.Context, identity.PasswordResetDelivery) error {
	stub.passwordReset++
	return nil
}
func (*identityDeliveryStub) DeliverEmailVerification(context.Context, identity.EmailVerificationDelivery) error {
	return nil
}

func TestIdentityLoginKeepsSessionSecretInHTTPOnlyCookie(t *testing.T) {
	created := identityHTTPCreatedSession(t)
	authentication := &authenticationUseCasesStub{loginResult: identity.LoginResult{
		User: identityHTTPUser(), Session: created,
	}}
	handler, _ := newIdentityHTTPHandler(t, authentication, &recoveryUseCasesStub{}, &identityDeliveryStub{})
	request := httptest.NewRequest(http.MethodPost, "/v1/auth/login", strings.NewReader(`{"email":"user@example.com","password":"a-private-password"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Forwarded-For", "203.0.113.99")
	request.RemoteAddr = "192.0.2.44:4321"
	recorder := httptest.NewRecorder()

	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status/body = %d/%s", recorder.Code, recorder.Body.String())
	}
	cookie := recorder.Result().Cookies()[0]
	if cookie.Value != created.Secret.Encoded() || !cookie.HttpOnly || cookie.Path != "/" {
		t.Fatalf("session cookie = %+v", cookie)
	}
	body := recorder.Body.String()
	if strings.Contains(body, created.Secret.Encoded()) || !strings.Contains(body, created.CSRFSecret.Encoded()) {
		t.Fatalf("login response exposed the wrong secret: %s", body)
	}
	if authentication.clientIP != "192.0.2.44" {
		t.Errorf("client IP = %q; forwarded address must not be trusted", authentication.clientIP)
	}
}

func TestIdentityRefreshRequiresOriginAndSessionBoundCSRF(t *testing.T) {
	created := identityHTTPCreatedSession(t)
	authentication := &authenticationUseCasesStub{refreshResult: created}
	handler, verifier := newIdentityHTTPHandler(t, authentication, &recoveryUseCasesStub{}, &identityDeliveryStub{})

	missingCSRF := httptest.NewRequest(http.MethodPost, "/v1/auth/refresh", nil)
	missingCSRF.AddCookie(&http.Cookie{Name: DefaultLocalSessionCookieName, Value: testSessionSecret})
	missingCSRF.Header.Set("Origin", "http://localhost:3000")
	missingRecorder := httptest.NewRecorder()
	handler.ServeHTTP(missingRecorder, missingCSRF)
	if missingRecorder.Code != http.StatusForbidden || authentication.refreshes != 0 {
		t.Fatalf("missing CSRF status/calls = %d/%d", missingRecorder.Code, authentication.refreshes)
	}

	valid := httptest.NewRequest(http.MethodPost, "/v1/auth/refresh", nil)
	valid.AddCookie(&http.Cookie{Name: DefaultLocalSessionCookieName, Value: testSessionSecret})
	valid.Header.Set("Origin", "http://localhost:3000")
	valid.Header.Set(CSRFHeaderName, testCSRFSecret)
	valid.RemoteAddr = "192.0.2.8:80"
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, valid)
	if recorder.Code != http.StatusOK {
		t.Fatalf("valid refresh status/body = %d/%s", recorder.Code, recorder.Body.String())
	}
	if verifier.csrf != testCSRFSecret || authentication.refreshes != 1 {
		t.Fatalf("CSRF/refresh calls = %q/%d", verifier.csrf, authentication.refreshes)
	}
}

func TestIdentityRecoveryFailsClosedWithoutDeliveryAndNeverReturnsToken(t *testing.T) {
	token, err := identity.NewOneTimeSecretGenerator().Generate()
	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}
	recovery := &recoveryUseCasesStub{passwordDelivery: &identity.PasswordResetDelivery{
		Email: "user@example.com", Token: token,
	}}
	handler, _ := newIdentityHTTPHandler(t, &authenticationUseCasesStub{}, recovery, nil)
	request := httptest.NewRequest(http.MethodPost, "/v1/auth/password-reset/request", strings.NewReader(`{"email":"user@example.com"}`))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusServiceUnavailable || recovery.requests != 0 {
		t.Fatalf("unavailable status/requests = %d/%d", recorder.Code, recovery.requests)
	}

	delivery := &identityDeliveryStub{}
	handler, _ = newIdentityHTTPHandler(t, &authenticationUseCasesStub{}, recovery, delivery)
	recorder = httptest.NewRecorder()
	request = httptest.NewRequest(http.MethodPost, "/v1/auth/password-reset/request", strings.NewReader(`{"email":"user@example.com"}`))
	request.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusAccepted || delivery.passwordReset != 1 {
		t.Fatalf("accepted status/deliveries = %d/%d", recorder.Code, delivery.passwordReset)
	}
	if strings.Contains(recorder.Body.String(), token.Encoded()) {
		t.Fatalf("recovery response exposed token: %s", recorder.Body.String())
	}
}

func TestIdentityPasswordSetupConfirmationUsesDedicatedRecoveryFlow(t *testing.T) {
	recovery := &recoveryUseCasesStub{}
	handler, _ := newIdentityHTTPHandler(
		t, &authenticationUseCasesStub{}, recovery, &identityDeliveryStub{},
	)
	request := httptest.NewRequest(
		http.MethodPost, "/v1/auth/password-setup/confirm",
		strings.NewReader(`{"token":"setup-token","newPassword":"orchid-summit-compass-57"}`),
	)
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusNoContent || recovery.setupCalls != 1 ||
		recovery.setupToken != "setup-token" ||
		recovery.setupPassword != "orchid-summit-compass-57" {
		t.Fatalf(
			"password setup HTTP result = status:%d calls:%d token:%q password:%q body:%s",
			recorder.Code, recovery.setupCalls, recovery.setupToken,
			recovery.setupPassword, recorder.Body.String(),
		)
	}

	recovery.setupErr = identity.ErrInvalidPasswordSetup
	request = httptest.NewRequest(
		http.MethodPost, "/v1/auth/password-setup/confirm",
		strings.NewReader(`{"token":"replayed-token","newPassword":"orchid-summit-compass-57"}`),
	)
	request.Header.Set("Content-Type", "application/json")
	recorder = httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusBadRequest ||
		!strings.Contains(recorder.Body.String(), `"code":"INVALID_PASSWORD_SETUP"`) {
		t.Fatalf("invalid password setup response = %d/%s", recorder.Code, recorder.Body.String())
	}
}

func TestIdentityJSONDecoderRejectsUnknownFieldsAndWrongMediaType(t *testing.T) {
	authentication := &authenticationUseCasesStub{}
	handler, _ := newIdentityHTTPHandler(t, authentication, &recoveryUseCasesStub{}, &identityDeliveryStub{})
	for _, test := range []struct {
		name, contentType, body string
		status                  int
	}{
		{name: "unknown field", contentType: "application/json", body: `{"email":"user@example.com","password":"secret","admin":true}`, status: http.StatusBadRequest},
		{name: "wrong content type", contentType: "text/plain", body: `{}`, status: http.StatusUnsupportedMediaType},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "/v1/auth/login", strings.NewReader(test.body))
			request.Header.Set("Content-Type", test.contentType)
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, request)
			if recorder.Code != test.status || authentication.logins != 0 {
				t.Fatalf("status/login calls = %d/%d", recorder.Code, authentication.logins)
			}
		})
	}
}

func newIdentityHTTPHandler(
	t *testing.T,
	authentication AuthenticationUseCases,
	recovery RecoveryUseCases,
	delivery IdentityDelivery,
) (http.Handler, *sessionVerifierStub) {
	t.Helper()
	policy, err := testBrowserPolicy()
	if err != nil {
		t.Fatalf("testBrowserPolicy() error = %v", err)
	}
	verifier := &sessionVerifierStub{principal: gatewayauth.Principal{
		UserID: sessionMiddlewareUserID, SessionID: sessionMiddlewareSessionID,
	}}
	logger := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	sessions, err := NewSessionMiddleware(logger, policy, verifier)
	if err != nil {
		t.Fatalf("NewSessionMiddleware() error = %v", err)
	}
	api, err := NewIdentityAPI(
		logger, policy, sessions, authentication, &invitationUseCasesStub{}, recovery, delivery, nil,
	)
	if err != nil {
		t.Fatalf("NewIdentityAPI() error = %v", err)
	}
	mux := http.NewServeMux()
	if err := api.Register(mux); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	return mux, verifier
}

func identityHTTPCreatedSession(t *testing.T) identity.CreatedSession {
	t.Helper()
	secret, csrf, err := identity.NewSessionSecretGenerator().Generate()
	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}
	now := time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC)
	return identity.CreatedSession{
		Secret: secret, CSRFSecret: csrf,
		Session: identity.Session{CreatedAt: now, AbsoluteExpiresAt: now.Add(12 * time.Hour)},
	}
}

func TestIdentitySecurityObservationUsesBoundedLabelsAndSafeLogs(t *testing.T) {
	var logs bytes.Buffer
	telemetry := &identitySecurityTelemetryStub{}
	api := &IdentityAPI{
		logger:            slog.New(slog.NewJSONHandler(&logs, nil)),
		securityTelemetry: telemetry,
	}
	request := httptest.NewRequest(http.MethodPost, "/v1/auth/login", nil)
	api.observeSecurity(
		request,
		identity.SecurityOperationLogin,
		identity.SecurityReasonAuthenticated,
		identity.ErrInvalidCredentials,
	)
	if telemetry.operation != "login" || telemetry.outcome != "failure" ||
		telemetry.reason != "invalid_credentials" {
		t.Fatalf("security metric = %+v", telemetry)
	}
	for _, sensitive := range []string{
		"submitted@example.com",
		"correct horse battery staple",
		"raw-session-secret",
		"raw-csrf-secret",
		"one-time-token",
	} {
		if strings.Contains(logs.String(), sensitive) {
			t.Errorf("security log contains sensitive value %q", sensitive)
		}
	}
	if !strings.Contains(logs.String(), `"operation":"login"`) ||
		!strings.Contains(logs.String(), `"reason":"invalid_credentials"`) {
		t.Errorf("security log = %s", logs.String())
	}
}

func identityHTTPUser() identity.User {
	now := time.Date(2026, 7, 28, 11, 0, 0, 0, time.UTC)
	return identity.User{
		ID: identity.UserID(sessionMiddlewareUserID), Email: "user@example.com",
		NormalizedEmail: "user@example.com", Status: identity.UserStatusActive,
		StatusChangedAt: now, CreatedAt: now, UpdatedAt: now,
	}
}
