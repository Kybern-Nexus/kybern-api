package resend

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/notification"
)

func TestAuthenticationEmailRouting(t *testing.T) {
	config := testConfig()
	config.AdminActionBaseURL = "https://admin.example.test"
	config.AcademyActionBaseURL = "https://academy.example.test"
	for _, tc := range []struct{ name, template, audience, origin, host, path string }{
		{"administrator invitation", "identity.invitation.v1", "admin", "https://academy.example.test", "admin.example.test", "/accept-invitation"},
		{"instructor invitation", "identity.invitation.v1", "academy", "https://admin.example.test", "academy.example.test", "/accept-invitation"},
		{"staff invitation", "workforce.invitation.v1", "admin", "", "admin.example.test", "/accept-staff-invitation"},
		{"admin reset", "identity.password_reset.v1", "", "https://admin.example.test", "admin.example.test", "/reset-password"},
		{"academy reset", "identity.password_reset.v1", "", "https://academy.example.test", "academy.example.test", "/reset-password"},
		{"admin verification", "identity.email_verification.v1", "", "https://admin.example.test", "admin.example.test", "/verify-email"},
		{"admin setup", "identity.password_setup.v1", "", "https://admin.example.test", "admin.example.test", "/set-password"},
		{"untrusted origin", "identity.password_reset.v1", "", "https://evil.example.test", "app.example.test", "/auth/reset-password"},
		{"prefix spoof", "identity.password_reset.v1", "", "https://admin.example.test.evil.test", "app.example.test", "/auth/reset-password"},
		{"applicant", "academy.applicant_access.v1", "", "https://admin.example.test", "academy.example.test", "/apply/confirm"},
		{"enrollment", "academy.enrollment.confirmed.v1", "", "https://admin.example.test", "academy.example.test", "/set-password"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := testMessage(t, tc.template)
			if tc.template == "academy.enrollment.confirmed.v1" {
				m.Action.Kind = "identity.password_setup.v1"
			}
			if tc.audience != "" {
				m.Parameters = map[string]string{"audience": tc.audience}
			}
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct{ Text, HTML string }
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Fatal(err)
				}
				found := false
				for _, line := range strings.Split(body.Text, "\n") {
					if !strings.HasPrefix(line, "https://") {
						continue
					}
					u, err := url.Parse(line)
					if err != nil || u.Host != tc.host || u.Path != tc.path || u.RawQuery != "" {
						t.Errorf("incorrect destination for %s", tc.name)
						continue
					}
					fragment, _ := url.ParseQuery(u.Fragment)
					if fragment.Get("token") != m.Action.Secret.Encoded() || !strings.Contains(body.HTML, line) {
						t.Error("action link is incomplete")
					}
					found = true
				}
				if !found {
					t.Error("no action link")
				}
				if tc.template == "workforce.invitation.v1" && !strings.Contains(body.Text, "application access is granted separately") {
					t.Error("staff copy implies automatic access")
				}
				if strings.Contains(body.Text, "expires after 7 days") {
					t.Error("invitation expiry is hardcoded")
				}
				_, _ = io.WriteString(w, `{"id":"74000000-0000-4000-8000-000000000002"}`)
			}))
			defer provider.Close()
			sender, err := New(config, nil)
			if err != nil {
				t.Fatal(err)
			}
			sender.endpoint = provider.URL + "/emails"
			if err := sender.Send(notification.WithActionOrigin(t.Context(), tc.origin), m); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestEnabledDeliveryRequiresAppRoutes(t *testing.T) {
	values := map[string]string{"IDENTITY_EMAIL_ENABLED": "true", "RESEND_API_KEY": testConfig().APIKey, "IDENTITY_EMAIL_FROM": testConfig().From, "IDENTITY_EMAIL_ACTION_BASE_URL": "https://academy.example.test", "IDENTITY_EMAIL_ADMIN_BASE_URL": "https://admin.example.test", "IDENTITY_EMAIL_ACADEMY_BASE_URL": "https://academy.example.test"}
	for _, key := range []string{"IDENTITY_EMAIL_ADMIN_BASE_URL", "IDENTITY_EMAIL_ACADEMY_BASE_URL"} {
		original := values[key]
		values[key] = ""
		if _, enabled, err := Load(func(k string) string { return values[k] }); err == nil || enabled {
			t.Error("missing app URL enabled delivery")
		}
		values[key] = "https://user:secret@example.test?redirect=evil"
		if _, enabled, err := Load(func(k string) string { return values[k] }); err == nil || enabled {
			t.Error("unsafe app URL enabled delivery")
		}
		values[key] = original
	}
}
