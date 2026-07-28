package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	gatewayauth "github.com/Kybern-Nexus/kybern-api/internal/gateway/auth"
	"github.com/Kybern-Nexus/kybern-api/internal/gateway/httpapi"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

const (
	gatewaySessionUserID       identity.UserID          = "d1111111-1111-4111-8111-111111111111"
	gatewaySessionCredentialID identity.CredentialID    = "d2222222-2222-4222-8222-222222222222"
	gatewaySessionFamilyID     identity.SessionFamilyID = "d3333333-3333-4333-8333-333333333333"
	gatewaySessionID           identity.SessionID       = "d4444444-4444-4444-8444-444444444444"
	gatewaySessionCookieName                            = "kybern_gateway_test_session"
)

func TestGatewaySessionMiddlewareAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(
		t,
		integration.WithMigrations(migrations.Files),
	)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	pool := testDatabase.OpenPool(t)

	createdAt := time.Now().UTC().Add(-5 * time.Minute).Truncate(time.Microsecond)
	createGatewaySessionSubject(t, ctx, pool, createdAt)
	sessions := identity.NewSessionRepository(pool)
	created, err := sessions.Create(ctx, identity.CreateSessionParams{
		FamilyID:          gatewaySessionFamilyID,
		SessionID:         gatewaySessionID,
		UserID:            gatewaySessionUserID,
		AuthenticatedBy:   gatewaySessionCredentialID,
		ClientIP:          "192.0.2.40",
		UserAgent:         "Kybern Gateway PostgreSQL integration test",
		CreatedAt:         createdAt.Add(2 * time.Minute),
		IdleExpiresAt:     createdAt.Add(32 * time.Minute),
		AbsoluteExpiresAt: createdAt.Add(12 * time.Hour),
	})
	if err != nil {
		t.Fatalf("create durable session: %v", err)
	}

	service, err := identity.NewPostgreSQLAuthenticationService(
		pool,
		identity.DefaultAuthenticationConfig(),
	)
	if err != nil {
		t.Fatalf("construct Identity authentication service: %v", err)
	}
	policy, err := httpapi.NewBrowserPolicy(httpapi.BrowserPolicyConfig{
		Environment:    "test",
		SessionCookie:  gatewaySessionCookieName,
		SecureCookie:   false,
		SameSite:       "Lax",
		TrustedOrigins: []string{"http://localhost:3000"},
	})
	if err != nil {
		t.Fatalf("construct browser policy: %v", err)
	}
	var logs bytes.Buffer
	middleware, err := httpapi.NewSessionMiddleware(
		slog.New(slog.NewTextHandler(&logs, nil)),
		policy,
		gatewayauth.NewIdentitySessionVerifier(service),
	)
	if err != nil {
		t.Fatalf("construct session middleware: %v", err)
	}

	protected := middleware.Require(http.HandlerFunc(func(
		w http.ResponseWriter,
		r *http.Request,
	) {
		principal, ok := gatewayauth.PrincipalFromContext(r.Context())
		if !ok {
			httpapi.WriteError(w, http.StatusInternalServerError, httpapi.APIError{
				Code: "MISSING_TEST_PRINCIPAL", Message: "Principal missing.",
			})
			return
		}
		httpapi.WriteSuccess(w, http.StatusOK, principal)
	}))
	server := httptest.NewServer(protected)
	defer server.Close()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookiejar.New() error = %v", err)
	}
	client := &http.Client{Jar: jar, Timeout: 5 * time.Second}
	serverURL, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("parse test server URL: %v", err)
	}

	assertGatewaySessionStatus(t, client, server.URL, http.StatusUnauthorized)
	jar.SetCookies(serverURL, []*http.Cookie{{
		Name:  gatewaySessionCookieName,
		Value: created.Secret.Encoded(),
		Path:  "/",
	}})
	response := gatewaySessionRequest(t, client, server.URL)
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("valid session status = %d", response.StatusCode)
	}
	var envelope struct {
		Data gatewayauth.Principal `json:"data"`
	}
	if err := json.NewDecoder(response.Body).Decode(&envelope); err != nil {
		t.Fatalf("decode protected response: %v", err)
	}
	if envelope.Data.UserID != string(gatewaySessionUserID) ||
		envelope.Data.SessionID != string(gatewaySessionID) {
		t.Fatalf("protected principal = %+v", envelope.Data)
	}

	if err := service.Logout(ctx, created.Secret.Encoded()); err != nil {
		t.Fatalf("revoke durable session: %v", err)
	}
	assertGatewaySessionStatus(t, client, server.URL, http.StatusUnauthorized)
	if len(jar.Cookies(serverURL)) != 0 {
		t.Fatalf("browser retained the rejected session cookie")
	}
	if bytes.Contains(logs.Bytes(), []byte(created.Secret.Encoded())) {
		t.Fatal("Gateway logs contain the raw session secret")
	}
}

func createGatewaySessionSubject(
	t *testing.T,
	ctx context.Context,
	pool identity.SessionDatabase,
	createdAt time.Time,
) {
	t.Helper()
	users := identity.NewUserRepository(pool)
	user, err := identity.NewUser(
		gatewaySessionUserID,
		"gateway-session@example.com",
		createdAt,
	)
	if err != nil {
		t.Fatalf("create user model: %v", err)
	}
	user, err = users.Create(ctx, user)
	if err != nil {
		t.Fatalf("store user: %v", err)
	}
	activatedAt := createdAt.Add(time.Minute)
	user.Status = identity.UserStatusActive
	user.StatusChangedAt = activatedAt
	user.EmailVerifiedAt = &activatedAt
	user.UpdatedAt = activatedAt
	if _, err := users.Update(ctx, user, createdAt); err != nil {
		t.Fatalf("activate user: %v", err)
	}

	credential, err := identity.NewPasswordCredential(
		identity.NewPasswordCredentialParams{
			ID:          gatewaySessionCredentialID,
			UserID:      gatewaySessionUserID,
			Algorithm:   identity.PasswordAlgorithmArgon2id,
			EncodedHash: "$argon2id$v=19$m=19456,t=2,p=1$c2FsdA$aGFzaA",
			CreatedAt:   createdAt,
		},
	)
	if err != nil {
		t.Fatalf("create credential model: %v", err)
	}
	if _, err := identity.NewCredentialRepository(pool).Create(ctx, credential); err != nil {
		t.Fatalf("store credential: %v", err)
	}
}

func assertGatewaySessionStatus(
	t *testing.T,
	client *http.Client,
	serverURL string,
	want int,
) {
	t.Helper()
	response := gatewaySessionRequest(t, client, serverURL)
	defer response.Body.Close()
	if response.StatusCode != want {
		t.Fatalf("protected status = %d, want %d", response.StatusCode, want)
	}
}

func gatewaySessionRequest(
	t *testing.T,
	client *http.Client,
	serverURL string,
) *http.Response {
	t.Helper()
	request, err := http.NewRequest(http.MethodGet, serverURL+"/protected", nil)
	if err != nil {
		t.Fatalf("create protected request: %v", err)
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("GET /protected: %v", err)
	}
	return response
}
