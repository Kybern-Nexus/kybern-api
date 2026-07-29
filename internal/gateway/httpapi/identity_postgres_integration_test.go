package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"testing"
	"time"

	gatewayauth "github.com/Kybern-Nexus/kybern-api/internal/gateway/auth"
	"github.com/Kybern-Nexus/kybern-api/internal/gateway/httpapi"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

const (
	identityHTTPUserID       identity.UserID       = "e1111111-1111-4111-8111-111111111111"
	identityHTTPCredentialID identity.CredentialID = "e2222222-2222-4222-8222-222222222222"
	identityHTTPPassword                           = "identity-http-integration-password"
	identityHTTPCookie                             = "kybern_identity_http_test_session"
)

func TestIdentityHTTPAuthenticationAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool := testDatabase.OpenPool(t)
	createIdentityHTTPSubject(t, ctx, pool)

	authenticationConfig := identity.DefaultAuthenticationConfig()
	authenticationConfig.MinimumActivityUpdateInterval = 0
	authentication, err := identity.NewPostgreSQLAuthenticationService(pool, authenticationConfig)
	if err != nil {
		t.Fatalf("construct authentication service: %v", err)
	}
	invitations, err := identity.NewPostgreSQLInvitationService(pool, identity.DefaultInvitationConfig())
	if err != nil {
		t.Fatalf("construct invitation service: %v", err)
	}
	recovery, err := identity.NewPostgreSQLRecoveryService(pool, identity.DefaultRecoveryConfig())
	if err != nil {
		t.Fatalf("construct recovery service: %v", err)
	}
	policy, err := httpapi.NewBrowserPolicy(httpapi.BrowserPolicyConfig{
		Environment: "test", SessionCookie: identityHTTPCookie, SameSite: "Lax",
		TrustedOrigins: []string{"http://localhost:3000"},
	})
	if err != nil {
		t.Fatalf("construct browser policy: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	sessions, err := httpapi.NewSessionMiddleware(
		logger, policy, gatewayauth.NewIdentitySessionVerifier(authentication),
	)
	if err != nil {
		t.Fatalf("construct session middleware: %v", err)
	}
	api, err := httpapi.NewIdentityAPI(
		logger, policy, sessions, authentication, invitations, recovery, nil, nil,
	)
	if err != nil {
		t.Fatalf("construct Identity API: %v", err)
	}
	mux := http.NewServeMux()
	if err := api.Register(mux); err != nil {
		t.Fatalf("register Identity API: %v", err)
	}
	server := httptest.NewServer(policy.CORS(mux))
	defer server.Close()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookie jar: %v", err)
	}
	client := &http.Client{Jar: jar, Timeout: 10 * time.Second}

	loginResponse := identityHTTPRequest(t, client, http.MethodPost, server.URL+"/v1/auth/login", `{"email":"identity-http@example.com","password":"`+identityHTTPPassword+`"}`, "")
	defer loginResponse.Body.Close()
	if loginResponse.StatusCode != http.StatusOK {
		t.Fatalf("login status = %d", loginResponse.StatusCode)
	}
	csrf := decodeIdentityHTTPCSrf(t, loginResponse)
	loginCookies := jar.Cookies(loginResponse.Request.URL)
	if len(loginCookies) != 1 || loginCookies[0].Name != identityHTTPCookie {
		t.Fatalf("login cookies = %+v", loginCookies)
	}
	firstSession := loginCookies[0].Value

	me := identityHTTPRequest(t, client, http.MethodGet, server.URL+"/v1/auth/me", "", "")
	me.Body.Close()
	if me.StatusCode != http.StatusOK {
		t.Fatalf("current-user status = %d", me.StatusCode)
	}

	refresh := identityHTTPRequest(t, client, http.MethodPost, server.URL+"/v1/auth/refresh", "", csrf)
	defer refresh.Body.Close()
	if refresh.StatusCode != http.StatusOK {
		t.Fatalf("refresh status = %d", refresh.StatusCode)
	}
	oldCSRF := csrf
	csrf = decodeIdentityHTTPCSrf(t, refresh)
	rotatedCookies := jar.Cookies(refresh.Request.URL)
	if len(rotatedCookies) != 1 || rotatedCookies[0].Value == firstSession {
		t.Fatalf("session was not rotated: %+v", rotatedCookies)
	}
	var lastSeenBefore time.Time
	if err := pool.QueryRow(ctx, `
		SELECT last_seen_at
		FROM auth.sessions
		WHERE user_id = $1::uuid AND status = 'active'`,
		identityHTTPUserID,
	).Scan(&lastSeenBefore); err != nil {
		t.Fatalf("read replacement activity: %v", err)
	}
	wrongCSRF := identityHTTPRequest(t, client, http.MethodPost, server.URL+"/v1/auth/logout", "", oldCSRF)
	wrongCSRF.Body.Close()
	if wrongCSRF.StatusCode != http.StatusForbidden {
		t.Fatalf("pre-rotation CSRF status = %d", wrongCSRF.StatusCode)
	}
	var lastSeenAfter time.Time
	if err := pool.QueryRow(ctx, `
		SELECT last_seen_at
		FROM auth.sessions
		WHERE user_id = $1::uuid AND status = 'active'`,
		identityHTTPUserID,
	).Scan(&lastSeenAfter); err != nil {
		t.Fatalf("re-read replacement activity: %v", err)
	}
	if !lastSeenAfter.Equal(lastSeenBefore) {
		t.Fatalf("rejected CSRF extended activity: before=%s after=%s", lastSeenBefore, lastSeenAfter)
	}

	logout := identityHTTPRequest(t, client, http.MethodPost, server.URL+"/v1/auth/logout", "", csrf)
	logout.Body.Close()
	if logout.StatusCode != http.StatusNoContent {
		t.Fatalf("logout status = %d", logout.StatusCode)
	}
	if len(jar.Cookies(logout.Request.URL)) != 0 {
		t.Fatal("logout did not clear the session cookie")
	}
	me = identityHTTPRequest(t, client, http.MethodGet, server.URL+"/v1/auth/me", "", "")
	me.Body.Close()
	if me.StatusCode != http.StatusUnauthorized {
		t.Fatalf("post-logout current-user status = %d", me.StatusCode)
	}
}

func createIdentityHTTPSubject(t *testing.T, ctx context.Context, pool identity.SessionDatabase) {
	t.Helper()
	createdAt := time.Now().UTC().Add(-time.Minute).Truncate(time.Microsecond)
	user, err := identity.NewUser(identityHTTPUserID, "identity-http@example.com", createdAt)
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	users := identity.NewUserRepository(pool)
	user, err = users.Create(ctx, user)
	if err != nil {
		t.Fatalf("store user: %v", err)
	}
	activatedAt := createdAt.Add(time.Second)
	user.Status = identity.UserStatusActive
	user.StatusChangedAt = activatedAt
	user.EmailVerifiedAt = &activatedAt
	user.UpdatedAt = activatedAt
	if _, err := users.Update(ctx, user, createdAt); err != nil {
		t.Fatalf("activate user: %v", err)
	}
	hash, err := identity.NewPasswordHasher().Hash([]byte(identityHTTPPassword))
	if err != nil {
		t.Fatalf("hash password: %v", err)
	}
	credential, err := identity.NewPasswordCredential(identity.NewPasswordCredentialParams{
		ID: identityHTTPCredentialID, UserID: user.ID,
		Algorithm: identity.PasswordAlgorithmArgon2id, EncodedHash: hash.Encoded(),
		CreatedAt: activatedAt,
	})
	if err != nil {
		t.Fatalf("create credential: %v", err)
	}
	if _, err := identity.NewCredentialRepository(pool).Create(ctx, credential); err != nil {
		t.Fatalf("store credential: %v", err)
	}
}

func identityHTTPRequest(
	t *testing.T,
	client *http.Client,
	method string,
	url string,
	body string,
	csrf string,
) *http.Response {
	t.Helper()
	request, err := http.NewRequest(method, url, bytes.NewBufferString(body))
	if err != nil {
		t.Fatalf("create %s request: %v", method, err)
	}
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	if csrf != "" {
		request.Header.Set("Origin", "http://localhost:3000")
		request.Header.Set(httpapi.CSRFHeaderName, csrf)
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("perform %s request: %v", method, err)
	}
	return response
}

func decodeIdentityHTTPCSrf(t *testing.T, response *http.Response) string {
	t.Helper()
	var envelope struct {
		Data struct {
			CSRFToken string `json:"csrfToken"`
		} `json:"data"`
	}
	if err := json.NewDecoder(response.Body).Decode(&envelope); err != nil {
		t.Fatalf("decode session response: %v", err)
	}
	if len(envelope.Data.CSRFToken) != 43 {
		t.Fatalf("CSRF token length = %d", len(envelope.Data.CSRFToken))
	}
	return envelope.Data.CSRFToken
}
