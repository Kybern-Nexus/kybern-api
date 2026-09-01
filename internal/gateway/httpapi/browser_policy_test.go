package httpapi

import (
	"bytes"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const (
	testSessionSecret = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
	testCSRFSecret    = "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB"
)

func TestProductionBrowserPolicyRequiresHostOnlySecureCookies(t *testing.T) {
	valid := BrowserPolicyConfig{
		Environment:    "production",
		SessionCookie:  DefaultProductionSessionCookieName,
		SecureCookie:   true,
		SameSite:       "Lax",
		TrustedOrigins: []string{"https://admin.example.com"},
	}
	if _, err := NewBrowserPolicy(valid); err != nil {
		t.Fatalf("NewBrowserPolicy() valid production error = %v", err)
	}

	tests := []struct {
		name   string
		mutate func(*BrowserPolicyConfig)
	}{
		{
			name: "insecure production cookie",
			mutate: func(config *BrowserPolicyConfig) {
				config.SecureCookie = false
			},
		},
		{
			name: "production cookie without Host prefix",
			mutate: func(config *BrowserPolicyConfig) {
				config.SessionCookie = DefaultLocalSessionCookieName
			},
		},
		{
			name: "HTTP production origin",
			mutate: func(config *BrowserPolicyConfig) {
				config.TrustedOrigins = []string{"http://admin.example.com"}
			},
		},
		{
			name: "SameSite None",
			mutate: func(config *BrowserPolicyConfig) {
				config.SameSite = "None"
			},
		},
		{
			name: "wildcard origin",
			mutate: func(config *BrowserPolicyConfig) {
				config.TrustedOrigins = []string{"*"}
			},
		},
		{
			name: "origin with path",
			mutate: func(config *BrowserPolicyConfig) {
				config.TrustedOrigins = []string{"https://admin.example.com/path"}
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			config := valid
			test.mutate(&config)
			if _, err := NewBrowserPolicy(config); !errors.Is(err, ErrInvalidBrowserPolicy) {
				t.Fatalf("NewBrowserPolicy() error = %v", err)
			}
		})
	}
}

func TestLocalBrowserPolicyRequiresDistinctNameWhenInsecure(t *testing.T) {
	_, err := NewBrowserPolicy(BrowserPolicyConfig{
		Environment:    "development",
		SessionCookie:  DefaultProductionSessionCookieName,
		SecureCookie:   false,
		SameSite:       "Lax",
		TrustedOrigins: []string{"http://localhost:3000"},
	})
	if !errors.Is(err, ErrInvalidBrowserPolicy) {
		t.Fatalf("NewBrowserPolicy() error = %v", err)
	}
}

func TestSessionCookieLifecycleUsesLockedAttributes(t *testing.T) {
	policy := testProductionBrowserPolicy(t)
	issuedAt := time.Date(2026, 7, 22, 12, 0, 0, 0, time.UTC)
	expiresAt := issuedAt.Add(12 * time.Hour)
	recorder := httptest.NewRecorder()
	if err := policy.WriteSessionCookie(
		recorder,
		testSessionSecret,
		issuedAt,
		expiresAt,
	); err != nil {
		t.Fatalf("WriteSessionCookie() error = %v", err)
	}
	cookies := recorder.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("Set-Cookie count = %d, want 1", len(cookies))
	}
	cookie := cookies[0]
	if cookie.Name != DefaultProductionSessionCookieName ||
		cookie.Value != testSessionSecret || cookie.Path != "/" ||
		cookie.Domain != "" || !cookie.Secure || !cookie.HttpOnly ||
		cookie.SameSite != http.SameSiteLaxMode ||
		cookie.MaxAge != int((12*time.Hour).Seconds()) ||
		!cookie.Expires.Equal(expiresAt) {
		t.Errorf("session cookie = %+v", cookie)
	}
	if recorder.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q", recorder.Header().Get("Cache-Control"))
	}

	request := httptest.NewRequest(http.MethodGet, "https://api.example.com/me", nil)
	request.AddCookie(cookie)
	secret, err := policy.ReadSessionSecret(request)
	if err != nil || secret != testSessionSecret {
		t.Fatalf("ReadSessionSecret() = %q, %v", secret, err)
	}

	clearRecorder := httptest.NewRecorder()
	if err := policy.ClearSessionCookie(clearRecorder); err != nil {
		t.Fatalf("ClearSessionCookie() error = %v", err)
	}
	cleared := clearRecorder.Result().Cookies()[0]
	if cleared.Name != cookie.Name || cleared.Value != "" ||
		cleared.Path != "/" || cleared.Domain != "" || !cleared.Secure ||
		!cleared.HttpOnly || cleared.SameSite != http.SameSiteLaxMode ||
		cleared.MaxAge != -1 || !cleared.Expires.Before(time.Now()) {
		t.Errorf("cleared session cookie = %+v", cleared)
	}
}

func TestSessionCookieRejectsMalformedAndAmbiguousSecrets(t *testing.T) {
	policy := testProductionBrowserPolicy(t)
	now := time.Now().UTC()
	if err := policy.WriteSessionCookie(
		httptest.NewRecorder(),
		"not-a-session-secret",
		now,
		now.Add(time.Hour),
	); !errors.Is(err, ErrInvalidSessionCookie) {
		t.Errorf("WriteSessionCookie() error = %v", err)
	}

	request := httptest.NewRequest(http.MethodGet, "https://api.example.com", nil)
	request.Header.Add(
		"Cookie",
		DefaultProductionSessionCookieName+"="+testSessionSecret+"; "+
			DefaultProductionSessionCookieName+"="+strings.Repeat("C", 43),
	)
	if _, err := policy.ReadSessionSecret(request); !errors.Is(err, ErrInvalidSessionCookie) {
		t.Errorf("ReadSessionSecret() duplicate error = %v", err)
	}

	bearerOnly := httptest.NewRequest(http.MethodGet, "https://api.example.com", nil)
	bearerOnly.Header.Set("Authorization", "Bearer "+testSessionSecret)
	if _, err := policy.ReadSessionSecret(bearerOnly); !errors.Is(err, ErrMissingSessionCookie) {
		t.Errorf("ReadSessionSecret() bearer-only error = %v", err)
	}
}

func TestBrowserMutationRequiresTrustedOriginAndSessionBoundCSRF(t *testing.T) {
	policy := testProductionBrowserPolicy(t)
	tests := []struct {
		name      string
		method    string
		origin    string
		fetchSite string
		csrf      string
		wantErr   error
	}{
		{name: "safe request", method: http.MethodGet},
		{name: "trusted mutation", method: http.MethodPost, origin: "https://admin.example.com", fetchSite: "same-site", csrf: testCSRFSecret},
		{name: "same-origin mutation", method: http.MethodPost, origin: "https://api.example.com", fetchSite: "same-origin", csrf: testCSRFSecret},
		{name: "missing origin", method: http.MethodPost, csrf: testCSRFSecret, wantErr: ErrUntrustedBrowserOrigin},
		{name: "untrusted origin", method: http.MethodPost, origin: "https://attacker.example", csrf: testCSRFSecret, wantErr: ErrUntrustedBrowserOrigin},
		{name: "cross-site metadata", method: http.MethodPost, origin: "https://admin.example.com", fetchSite: "cross-site", csrf: testCSRFSecret, wantErr: ErrUntrustedBrowserOrigin},
		{name: "missing token", method: http.MethodPost, origin: "https://admin.example.com", wantErr: ErrMissingCSRFToken},
		{name: "wrong token", method: http.MethodPost, origin: "https://admin.example.com", csrf: strings.Repeat("C", 43), wantErr: ErrInvalidCSRFToken},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(test.method, "https://api.example.com/resource", nil)
			if test.origin != "" {
				request.Header.Set("Origin", test.origin)
			}
			if test.fetchSite != "" {
				request.Header.Set("Sec-Fetch-Site", test.fetchSite)
			}
			if test.csrf != "" {
				request.Header.Set(CSRFHeaderName, test.csrf)
			}
			err := policy.ValidateBrowserMutation(request, testCSRFSecret)
			if !errors.Is(err, test.wantErr) {
				t.Errorf("ValidateBrowserMutation() error = %v, want %v", err, test.wantErr)
			}
		})
	}

	duplicateOrigin := httptest.NewRequest(
		http.MethodPost,
		"https://api.example.com/resource",
		nil,
	)
	duplicateOrigin.Header.Add("Origin", "https://admin.example.com")
	duplicateOrigin.Header.Add("Origin", "https://attacker.example")
	duplicateOrigin.Header.Set(CSRFHeaderName, testCSRFSecret)
	if err := policy.ValidateBrowserMutation(
		duplicateOrigin,
		testCSRFSecret,
	); !errors.Is(err, ErrUntrustedBrowserOrigin) {
		t.Errorf("duplicate Origin error = %v", err)
	}
}

func TestCORSEnforcesExactCredentialedOriginAndBoundedPreflight(t *testing.T) {
	policy := testProductionBrowserPolicy(t)
	nextCalls := 0
	handler := policy.CORS(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		nextCalls++
		w.WriteHeader(http.StatusOK)
	}))

	trusted := httptest.NewRecorder()
	trustedRequest := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	trustedRequest.Header.Set("Origin", "https://admin.example.com")
	handler.ServeHTTP(trusted, trustedRequest)
	if trusted.Code != http.StatusOK ||
		trusted.Header().Get("Access-Control-Allow-Origin") != "https://admin.example.com" ||
		trusted.Header().Get("Access-Control-Allow-Credentials") != "true" ||
		trusted.Header().Get("Access-Control-Expose-Headers") == "" {
		t.Errorf("trusted CORS response = %d, %v", trusted.Code, trusted.Header())
	}
	if trusted.Header().Get("Access-Control-Allow-Origin") == "*" {
		t.Error("credentialed CORS used a wildcard origin")
	}

	sameOrigin := httptest.NewRecorder()
	sameOriginRequest := httptest.NewRequest(http.MethodGet, "https://api.example.com/docs", nil)
	sameOriginRequest.Header.Set("Origin", "https://api.example.com")
	sameOriginRequest.Header.Set("X-Forwarded-Host", "attacker.example")
	handler.ServeHTTP(sameOrigin, sameOriginRequest)
	if sameOrigin.Code != http.StatusOK ||
		sameOrigin.Header().Get("Access-Control-Allow-Origin") != "https://api.example.com" {
		t.Errorf("same-origin CORS response = %d, %v", sameOrigin.Code, sameOrigin.Header())
	}

	preflight := httptest.NewRecorder()
	preflightRequest := httptest.NewRequest(http.MethodOptions, "/v1/resource", nil)
	preflightRequest.Header.Set("Origin", "https://admin.example.com")
	preflightRequest.Header.Set("Access-Control-Request-Method", http.MethodPost)
	preflightRequest.Header.Set(
		"Access-Control-Request-Headers",
		"content-type, idempotency-key, x-csrf-token",
	)
	handler.ServeHTTP(preflight, preflightRequest)
	if preflight.Code != http.StatusNoContent ||
		preflight.Header().Get("Access-Control-Allow-Methods") == "" ||
		preflight.Header().Get("Access-Control-Allow-Headers") == "" ||
		preflight.Header().Get("Access-Control-Max-Age") != "600" {
		t.Errorf("preflight response = %d, %v", preflight.Code, preflight.Header())
	}

	for _, request := range []*http.Request{
		func() *http.Request {
			r := httptest.NewRequest(http.MethodGet, "/healthz", nil)
			r.Header.Set("Origin", "https://attacker.example")
			return r
		}(),
		func() *http.Request {
			r := httptest.NewRequest(http.MethodOptions, "/v1/resource", nil)
			r.Header.Set("Origin", "https://admin.example.com")
			r.Header.Set("Access-Control-Request-Method", http.MethodPost)
			r.Header.Set("Access-Control-Request-Headers", "authorization")
			return r
		}(),
	} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusForbidden {
			t.Errorf("denied CORS status = %d, want 403", recorder.Code)
		}
	}
	if nextCalls != 2 {
		t.Errorf("next handler calls = %d, want 2", nextCalls)
	}
}

func TestServerAppliesConfiguredBrowserPolicy(t *testing.T) {
	server := NewServer(
		8080,
		slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)),
		WithBrowserPolicy(testProductionBrowserPolicy(t)),
	)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	request.Header.Set("Origin", "https://admin.example.com")
	server.httpServer.Handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK ||
		recorder.Header().Get("Access-Control-Allow-Origin") != "https://admin.example.com" {
		t.Fatalf("Gateway browser policy response = %d, %v", recorder.Code, recorder.Header())
	}
}

func testProductionBrowserPolicy(t *testing.T) *BrowserPolicy {
	t.Helper()
	policy, err := NewBrowserPolicy(BrowserPolicyConfig{
		Environment:    "production",
		SessionCookie:  DefaultProductionSessionCookieName,
		SecureCookie:   true,
		SameSite:       "Lax",
		TrustedOrigins: []string{"https://admin.example.com"},
	})
	if err != nil {
		t.Fatalf("NewBrowserPolicy() error = %v", err)
	}
	return policy
}
