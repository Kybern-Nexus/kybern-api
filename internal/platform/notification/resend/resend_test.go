package resend

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/mail"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/notification"
	"github.com/google/uuid"
)

func testConfig() Config {
	return Config{APIKey: "re_synthetic_test_key", From: "Kybern <security@example.test>", ActionBaseURL: "https://app.example.test/auth"}
}

func testMessage(t *testing.T, template string) notification.Message {
	t.Helper()
	secret, err := notification.NewOneTimeSecret(base64.RawURLEncoding.EncodeToString([]byte(strings.Repeat("a", 32))))
	if err != nil {
		t.Fatal(err)
	}
	return notification.Message{CorrelationID: uuid.NewString(), IdempotencyKey: uuid.NewString(), Template: template, Recipient: "recipient@example.test", Action: &notification.OneTimeAction{Kind: template, Secret: secret, ExpiresAt: time.Now().Add(time.Hour)}}
}

func TestConfiguration(t *testing.T) {
	for _, enabled := range []string{"", "false"} {
		_, on, err := Load(func(k string) string {
			if k == "IDENTITY_EMAIL_ENABLED" {
				return enabled
			}
			return "invalid"
		})
		if err != nil || on {
			t.Fatal("disabled delivery inspected staged credentials")
		}
	}
	c := testConfig()
	for name, edit := range map[string]func(*Config){
		"key":              func(c *Config) { c.APIKey = "re_" },
		"header injection": func(c *Config) { c.APIKey += "\nvalue" },
		"from":             func(c *Config) { c.From = "not-an-address" },
		"from injection":   func(c *Config) { c.From += "\r\nBcc: other@example.test" },
		"http":             func(c *Config) { c.ActionBaseURL = "http://app.example.test"; c.AllowLocalHTTP = true },
		"local production": func(c *Config) { c.ActionBaseURL = "http://localhost:3000" },
		"query":            func(c *Config) { c.ActionBaseURL += "?token=bad" },
		"empty query":      func(c *Config) { c.ActionBaseURL += "?" },
		"fragment":         func(c *Config) { c.ActionBaseURL += "#bad" },
		"credentials":      func(c *Config) { c.ActionBaseURL = "https://user:pass@example.test" },
	} {
		t.Run(name, func(t *testing.T) {
			bad := c
			edit(&bad)
			if _, err := New(bad, nil); !errors.Is(err, ErrConfiguration) {
				t.Fatal("accepted invalid configuration")
			}
		})
	}
	for _, env := range []string{"development", "test", "production"} {
		values := map[string]string{"APP_ENV": env, "IDENTITY_EMAIL_ENABLED": "true", "RESEND_API_KEY": c.APIKey, "IDENTITY_EMAIL_FROM": c.From, "IDENTITY_EMAIL_ACTION_BASE_URL": "http://localhost:3000", "IDENTITY_EMAIL_ADMIN_BASE_URL": "http://localhost:3001", "IDENTITY_EMAIL_ACADEMY_BASE_URL": "http://localhost:3000"}
		_, on, err := Load(func(k string) string { return values[k] })
		if env == "production" {
			if err == nil || on {
				t.Fatal("enabled HTTP links in production")
			}
		} else if err != nil || !on {
			t.Fatal("rejected local development URL")
		}
	}
	if _, _, err := Load(func(string) string { return "TRUE" }); err == nil {
		t.Fatal("accepted ambiguous enable flag")
	}
	for _, verb := range []string{"%v", "%+v", "%#v"} {
		if strings.Contains(fmt.Sprintf(verb, c), c.APIKey) {
			t.Fatal("configuration leaked key")
		}
	}
	if _, err := json.Marshal(c); err == nil {
		t.Fatal("configuration serialized")
	}
	sender, _ := New(c, nil)
	for _, verb := range []string{"%v", "%+v", "%#v"} {
		if strings.Contains(fmt.Sprintf(verb, sender), c.APIKey) {
			t.Fatal("sender leaked key")
		}
	}
}

func TestSendActionTemplates(t *testing.T) {
	for kind, path := range map[string]string{"identity.email_verification.v1": "/verify-email", "identity.password_reset.v1": "/reset-password", "identity.password_setup.v1": "/set-password", "identity.invitation.v1": "/accept-invitation", "academy.applicant_access.v1": "/apply/confirm"} {
		t.Run(kind, func(t *testing.T) {
			m := testMessage(t, kind)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "POST" || r.URL.Path != "/emails" || r.Header.Get("Authorization") != "Bearer "+testConfig().APIKey || r.Header.Get("Idempotency-Key") != m.IdempotencyKey || r.Header.Get("Content-Type") != "application/json" || r.UserAgent() == "" {
					t.Error("invalid provider request")
				}
				var p struct {
					From, Subject, Text, HTML string
					To                        []string
				}
				if json.NewDecoder(r.Body).Decode(&p) != nil {
					t.Error("invalid provider JSON")
				}
				from, fromErr := mail.ParseAddress(p.From)
				configuredFrom, _ := mail.ParseAddress(testConfig().From)
				brandName, brandKey := "Kybern Nexus", "nexus"
				if strings.HasPrefix(kind, "academy.") {
					brandName, brandKey = "Kybern Academy", "academy"
				}
				if len(p.To) != 1 || p.To[0] != m.Recipient || fromErr != nil || from.Address != configuredFrom.Address || from.Name != brandName || p.Subject == "" {
					t.Error("invalid envelope")
				}
				if !strings.Contains(p.HTML, "https://app.example.test/brand/"+brandKey+"-email.png") || !strings.Contains(p.HTML, `alt="`+brandName+`"`) {
					t.Error("missing product branding")
				}
				var link string
				for _, line := range strings.Split(p.Text, "\n") {
					if strings.HasPrefix(line, "https://") {
						link = line
					}
				}
				u, err := url.Parse(link)
				if err != nil || u.Host != "app.example.test" || u.Path != "/auth"+path || u.RawQuery != "" {
					t.Error("invalid action link")
				}
				fragment, _ := url.ParseQuery(u.Fragment)
				if fragment.Get("token") != m.Action.Secret.Encoded() || !strings.Contains(p.HTML, link) {
					t.Error("missing protected action")
				}
				_, _ = io.WriteString(w, `{"id":"`+uuid.NewString()+`"}`)
			}))
			defer server.Close()
			sender, err := New(testConfig(), nil)
			if err != nil {
				t.Fatal(err)
			}
			sender.endpoint = server.URL + "/emails"
			if err := sender.Send(t.Context(), m); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestSendEnrollmentConfirmedTemplate(t *testing.T) {
	t.Run("with password setup action", func(t *testing.T) {
		m := testMessage(t, "academy.enrollment.confirmed.v1")
		m.Action.Kind = "identity.password_setup.v1"
		m.Parameters = map[string]string{"course_name": "Distributed Systems"}
		var capturedURL, capturedSubject string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var p struct {
				Subject, Text string
			}
			_ = json.NewDecoder(r.Body).Decode(&p)
			capturedSubject = p.Subject
			for _, line := range strings.Split(p.Text, "\n") {
				if strings.HasPrefix(line, "https://") {
					capturedURL = line
				}
			}
			_, _ = io.WriteString(w, `{"id":"`+uuid.NewString()+`"}`)
		}))
		defer server.Close()
		sender, err := New(testConfig(), nil)
		if err != nil {
			t.Fatal(err)
		}
		sender.endpoint = server.URL + "/emails"
		if err := sender.Send(t.Context(), m); err != nil {
			t.Fatal(err)
		}
		if capturedSubject != "Welcome to Distributed Systems - Set up your password" {
			t.Fatalf("unexpected subject: %s", capturedSubject)
		}
		u, err := url.Parse(capturedURL)
		if err != nil || u.Path != "/auth/set-password" {
			t.Fatalf("unexpected action link path: %v", capturedURL)
		}
		frag, _ := url.ParseQuery(u.Fragment)
		if frag.Get("token") != m.Action.Secret.Encoded() {
			t.Fatalf("missing or incorrect token fragment in %v", capturedURL)
		}
	})

	t.Run("without action for existing identity", func(t *testing.T) {
		m := testMessage(t, "academy.enrollment.confirmed.v1")
		m.Action = nil
		m.Parameters = map[string]string{"course_name": "Distributed Systems"}
		var capturedURL, capturedSubject string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var p struct {
				Subject, Text string
			}
			_ = json.NewDecoder(r.Body).Decode(&p)
			capturedSubject = p.Subject
			for _, line := range strings.Split(p.Text, "\n") {
				if strings.HasPrefix(line, "https://") {
					capturedURL = line
				}
			}
			_, _ = io.WriteString(w, `{"id":"`+uuid.NewString()+`"}`)
		}))
		defer server.Close()
		sender, err := New(testConfig(), nil)
		if err != nil {
			t.Fatal(err)
		}
		sender.endpoint = server.URL + "/emails"
		if err := sender.Send(t.Context(), m); err != nil {
			t.Fatal(err)
		}
		if capturedSubject != "Enrollment confirmed: Distributed Systems" {
			t.Fatalf("unexpected subject: %s", capturedSubject)
		}
		u, err := url.Parse(capturedURL)
		if err != nil || u.Path != "/auth/login" || u.Fragment != "" {
			t.Fatalf("unexpected link without action: %v", capturedURL)
		}
	})

	t.Run("invalid action kind rejected", func(t *testing.T) {
		m := testMessage(t, "academy.enrollment.confirmed.v1")
		m.Action.Kind = "identity.email_verification.v1"
		sender, err := New(testConfig(), nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := sender.Send(t.Context(), m); !errors.Is(err, notification.ErrInvalidMessage) {
			t.Fatalf("expected ErrInvalidMessage, got %v", err)
		}
	})
}

func TestSendFailureBoundsAndNoRedirect(t *testing.T) {
	for name, result := range map[string]struct {
		status int
		body   string
	}{
		"unauthorized": {401, "secret provider details"}, "throttled": {429, "private recipient"}, "outage": {500, "internal"}, "redirect": {302, ""}, "invalid JSON": {200, "not JSON"}, "missing ID": {200, `{}`}, "invalid ID": {200, `{"id":"not-a-uuid"}`}, "nil ID": {200, `{"id":"00000000-0000-0000-0000-000000000000"}`}, "large": {200, strings.Repeat("x", 4097)},
	} {
		t.Run(name, func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				w.Header().Set("Location", "/redirect-target")
				w.WriteHeader(result.status)
				_, _ = io.WriteString(w, result.body)
			}))
			defer server.Close()
			sender, _ := New(testConfig(), nil)
			sender.endpoint = server.URL
			if err := sender.Send(t.Context(), testMessage(t, "identity.email_verification.v1")); err != notification.ErrDeliveryUnavailable {
				t.Fatal("provider error was not sanitized")
			}
			if requests.Load() != 1 {
				t.Fatal("retried or followed redirect")
			}
		})
	}
	sender, _ := New(testConfig(), nil)
	if sender.client.Timeout != 10*time.Second {
		t.Fatal("unbounded timeout")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if sender.Send(ctx, testMessage(t, "identity.email_verification.v1")) != notification.ErrDeliveryUnavailable {
		t.Fatal("ignored cancellation")
	}
	for i := 0; i < 4; i++ {
		sender.slots <- struct{}{}
	}
	if sender.Send(t.Context(), testMessage(t, "identity.email_verification.v1")) != notification.ErrDeliveryUnavailable {
		t.Fatal("ignored concurrency bound")
	}
	for _, kind := range []string{"workforce.unsupported.v1", "academy.enrollment.v1"} {
		if sender.Send(t.Context(), testMessage(t, kind)) != notification.ErrInvalidMessage {
			t.Fatal("accepted unsupported template")
		}
	}
	m := testMessage(t, "identity.email_verification.v1")
	m.Action.Kind = "identity.password_reset.v1"
	if sender.Send(t.Context(), m) != notification.ErrInvalidMessage {
		t.Fatal("accepted mismatched action")
	}
	m = testMessage(t, "identity.email_verification.v1")
	m.Action.ExpiresAt = time.Now().Add(-time.Second)
	if sender.Send(t.Context(), m) != notification.ErrInvalidMessage {
		t.Fatal("accepted expired action")
	}
}

type retainedBodyTransport struct{ body io.ReadCloser }

func (tr *retainedBodyTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	tr.body = r.Body
	return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"id":"` + uuid.NewString() + `"}`)), Request: r}, nil
}

func TestRequestBufferRemainsOwnedByHTTPTransport(t *testing.T) {
	transport := &retainedBodyTransport{}
	sender, _ := New(testConfig(), &http.Client{Transport: transport})
	if err := sender.Send(t.Context(), testMessage(t, "identity.email_verification.v1")); err != nil {
		t.Fatal(err)
	}
	defer transport.body.Close()
	raw, err := io.ReadAll(transport.body)
	if err != nil || !json.Valid(raw) {
		t.Fatal("mutated request buffer before the transport released it")
	}
}
