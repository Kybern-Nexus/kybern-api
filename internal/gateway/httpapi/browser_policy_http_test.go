package httpapi

import (
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestBrowserPolicyAgainstHTTP(t *testing.T) {
	policy, err := NewBrowserPolicy(BrowserPolicyConfig{
		Environment:    "test",
		SessionCookie:  "__Host-kybern_test_session",
		SecureCookie:   true,
		SameSite:       "Lax",
		TrustedOrigins: []string{"https://frontend.example"},
	})
	if err != nil {
		t.Fatalf("NewBrowserPolicy() error = %v", err)
	}
	issuedAt := time.Now().UTC().Truncate(time.Second)
	mux := http.NewServeMux()
	mux.HandleFunc("POST /login", func(w http.ResponseWriter, _ *http.Request) {
		if err := policy.WriteSessionCookie(
			w,
			testSessionSecret,
			issuedAt,
			issuedAt.Add(time.Hour),
		); err != nil {
			t.Errorf("WriteSessionCookie() error = %v", err)
			http.Error(w, "cookie failure", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /protected", func(w http.ResponseWriter, r *http.Request) {
		secret, readErr := policy.ReadSessionSecret(r)
		if readErr != nil || secret != testSessionSecret {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		if csrfErr := policy.ValidateBrowserMutation(r, testCSRFSecret); csrfErr != nil {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /logout", func(w http.ResponseWriter, r *http.Request) {
		if csrfErr := policy.ValidateBrowserMutation(r, testCSRFSecret); csrfErr != nil {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if clearErr := policy.ClearSessionCookie(w); clearErr != nil {
			t.Errorf("ClearSessionCookie() error = %v", clearErr)
			http.Error(w, "cookie failure", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	server := httptest.NewTLSServer(policy.CORS(mux))
	defer server.Close()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookiejar.New() error = %v", err)
	}
	client := server.Client()
	client.Jar = jar

	login := newBrowserPolicyRequest(t, http.MethodPost, server.URL+"/login")
	response, err := client.Do(login)
	if err != nil {
		t.Fatalf("POST /login error = %v", err)
	}
	closeBrowserPolicyResponse(t, response)
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("POST /login status = %d", response.StatusCode)
	}
	setCookie := response.Header.Get("Set-Cookie")
	for _, attribute := range []string{
		"__Host-kybern_test_session=",
		"Path=/",
		"Max-Age=3600",
		"HttpOnly",
		"Secure",
		"SameSite=Lax",
	} {
		if !strings.Contains(setCookie, attribute) {
			t.Errorf("Set-Cookie missing %q: %s", attribute, setCookie)
		}
	}
	if strings.Contains(strings.ToLower(setCookie), "domain=") {
		t.Errorf("Set-Cookie contains Domain: %s", setCookie)
	}
	if len(jar.Cookies(login.URL)) != 1 {
		t.Fatalf("browser cookie jar count = %d, want 1", len(jar.Cookies(login.URL)))
	}

	protected := newBrowserPolicyRequest(t, http.MethodPost, server.URL+"/protected")
	protected.Header.Set(CSRFHeaderName, testCSRFSecret)
	response, err = client.Do(protected)
	if err != nil {
		t.Fatalf("POST /protected error = %v", err)
	}
	closeBrowserPolicyResponse(t, response)
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("POST /protected status = %d", response.StatusCode)
	}

	untrusted := newBrowserPolicyRequest(t, http.MethodPost, server.URL+"/protected")
	untrusted.Header.Set("Origin", "https://attacker.example")
	untrusted.Header.Set(CSRFHeaderName, testCSRFSecret)
	response, err = client.Do(untrusted)
	if err != nil {
		t.Fatalf("untrusted POST /protected error = %v", err)
	}
	closeBrowserPolicyResponse(t, response)
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("untrusted POST /protected status = %d", response.StatusCode)
	}

	logout := newBrowserPolicyRequest(t, http.MethodPost, server.URL+"/logout")
	logout.Header.Set(CSRFHeaderName, testCSRFSecret)
	response, err = client.Do(logout)
	if err != nil {
		t.Fatalf("POST /logout error = %v", err)
	}
	closeBrowserPolicyResponse(t, response)
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("POST /logout status = %d", response.StatusCode)
	}
	if len(jar.Cookies(logout.URL)) != 0 {
		t.Fatalf("browser cookie jar retained session after logout")
	}
}

func newBrowserPolicyRequest(
	t *testing.T,
	method string,
	url string,
) *http.Request {
	t.Helper()
	request, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatalf("http.NewRequest() error = %v", err)
	}
	request.Header.Set("Origin", "https://frontend.example")
	request.Header.Set("Sec-Fetch-Site", "same-site")
	return request
}

func closeBrowserPolicyResponse(t *testing.T, response *http.Response) {
	t.Helper()
	if response == nil || response.Body == nil {
		t.Fatal("HTTP response body is unavailable")
	}
	if _, err := io.Copy(io.Discard, response.Body); err != nil {
		t.Errorf("drain HTTP response: %v", err)
	}
	if err := response.Body.Close(); err != nil && !errors.Is(err, http.ErrBodyReadAfterClose) {
		t.Errorf("close HTTP response: %v", err)
	}
}
