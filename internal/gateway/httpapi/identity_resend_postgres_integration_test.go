package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/identitynotification"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/notification/resend"
	"github.com/google/uuid"
)

// Only the test transport changes the destination. Production always uses the
// fixed Resend HTTPS endpoint; no live account or real recipient is involved.
type identityResendTestTransport struct{ target *url.URL }

func (tr identityResendTestTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	clone := r.Clone(r.Context())
	u := *r.URL
	clone.URL = &u
	clone.URL.Scheme, clone.URL.Host = tr.target.Scheme, tr.target.Host
	return http.DefaultTransport.RoundTrip(clone)
}

func TestIdentityResendJourneyAgainstPostgreSQL(t *testing.T) {
	var mu sync.Mutex
	var messages []struct {
		To   []string
		Text string
	}
	fail := false
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		var m struct {
			To   []string
			Text string
		}
		if r.URL.Path != "/emails" || r.Header.Get("Authorization") != "Bearer re_synthetic_gateway_test" || json.NewDecoder(r.Body).Decode(&m) != nil {
			t.Error("invalid Resend HTTP request")
			w.WriteHeader(400)
			return
		}
		messages = append(messages, m)
		if fail {
			w.WriteHeader(503)
			_, _ = io.WriteString(w, "provider-private-failure")
			return
		}
		_, _ = io.WriteString(w, `{"id":"`+uuid.NewString()+`"}`)
	}))
	defer provider.Close()
	endpoint, _ := url.Parse(provider.URL)
	sender, err := resend.New(resend.Config{APIKey: "re_synthetic_gateway_test", From: "Kybern <security@example.test>", ActionBaseURL: identityE2EOrigin, AllowLocalHTTP: true}, &http.Client{Transport: identityResendTestTransport{endpoint}})
	if err != nil {
		t.Fatal(err)
	}
	delivery, err := identitynotification.New(sender)
	if err != nil {
		t.Fatal(err)
	}
	h := newIdentityE2EHarnessWithDelivery(t, delivery)
	client := h.newClient(t)
	post := func(path string, body any, want int) identityE2EResponse {
		t.Helper()
		response := h.requestJSON(t, client, "POST", path, body, "")
		response.assertStatus(t, want)
		return response
	}
	count := func() int { mu.Lock(); defer mu.Unlock(); return len(messages) }
	tokenFor := func(email, path string) string {
		t.Helper()
		mu.Lock()
		defer mu.Unlock()
		for i := len(messages) - 1; i >= 0; i-- {
			m := messages[i]
			if len(m.To) != 1 || m.To[0] != email {
				continue
			}
			for _, line := range strings.Split(m.Text, "\n") {
				if !strings.HasPrefix(line, "http://") {
					continue
				}
				u, err := url.Parse(line)
				if err != nil || u.Path != path || u.RawQuery != "" {
					continue
				}
				fragment, _ := url.ParseQuery(u.Fragment)
				token := fragment.Get("token")
				if token != "" {
					h.rememberSensitive(token)
					return token
				}
			}
		}
		t.Fatal("missing expected action email")
		return ""
	}
	importUser := func(email string) identity.LegacyPrincipal {
		t.Helper()
		u, err := identity.NewUser(identity.UserID(uuid.NewString()), email, time.Now().UTC().Add(-24*time.Hour).Truncate(time.Microsecond))
		if err != nil {
			t.Fatal(err)
		}
		p := identity.LegacyPrincipal{User: u}
		if err := h.pool.WithinTransaction(h.ctx, func(tx database.Transaction) error {
			_, err := identity.ImportLegacyPrincipal(h.ctx, tx, p)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return p
	}
	email := "imported-no-password@example.test"
	p := importUser(email)
	if count() != 0 {
		t.Fatal("import sent onboarding email")
	}
	accepted := post("/v1/auth/password-setup/request", map[string]string{"email": email}, 202)
	if count() != 0 {
		t.Fatal("unverified user received setup")
	}
	post("/v1/auth/email-verification/request", map[string]string{"email": email}, 202)
	verification := tokenFor(email, "/verify-email")
	post("/v1/auth/email-verification/confirm", map[string]string{"token": verification}, 200)
	post("/v1/auth/email-verification/confirm", map[string]string{"token": verification}, 400)
	post("/v1/auth/password-setup/request", map[string]string{"email": email}, 202)
	setup := tokenFor(email, "/set-password")
	password := "migrated-copper-forest-unique-91"
	h.rememberSensitive(password, "re_synthetic_gateway_test", email, "provider-private-failure")
	post("/v1/auth/password-setup/confirm", map[string]string{"token": setup, "newPassword": password}, 204)
	post("/v1/auth/password-setup/confirm", map[string]string{"token": setup, "newPassword": password}, 400)
	if err := h.pool.WithinTransaction(h.ctx, func(tx database.Transaction) error {
		replayed, err := identity.ImportLegacyPrincipal(h.ctx, tx, p)
		if err == nil && !replayed {
			t.Error("import did not recognize receipt")
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var algorithm string
	if err := h.pool.QueryRow(h.ctx, `SELECT password_algorithm FROM auth.credentials WHERE user_id=$1 AND status='active'`, p.User.ID).Scan(&algorithm); err != nil || algorithm != "argon2id" {
		t.Fatal("setup credential missing or overwritten by replay")
	}
	h.login(t, client, email, password, 200)
	before := count()
	for _, address := range []string{email, "unknown@example.test", identityE2EStudentEmail} {
		response := post("/v1/auth/password-setup/request", map[string]string{"email": address}, 202)
		if string(response.body) != string(accepted.body) {
			t.Fatal("setup acceptance disclosed eligibility")
		}
	}
	if count() != before {
		t.Fatal("ineligible request sent email")
	}
	post("/v1/auth/password-setup/request", map[string]string{"email": "invalid"}, 400)
	post("/v1/auth/password-setup/request", map[string]string{"email": email, "extra": "invalid"}, 400)
	post("/v1/auth/password-reset/request", map[string]string{"email": email}, 202)
	reset := tokenFor(email, "/reset-password")
	newPassword := "migrated-recovered-forest-unique-52"
	h.rememberSensitive(newPassword)
	post("/v1/auth/password-reset/confirm", map[string]string{"token": reset, "newPassword": newPassword}, 204)
	h.login(t, h.newClient(t), email, newPassword, 200)

	failedEmail := "imported-provider-failure@example.test"
	failedPrincipal := importUser(failedEmail)
	post("/v1/auth/email-verification/request", map[string]string{"email": failedEmail}, 202)
	post("/v1/auth/email-verification/confirm", map[string]string{"token": tokenFor(failedEmail, "/verify-email")}, 200)
	mu.Lock()
	fail = true
	mu.Unlock()
	response := post("/v1/auth/password-setup/request", map[string]string{"email": failedEmail}, 202)
	if string(response.body) != string(accepted.body) {
		t.Fatal("provider failure disclosed eligibility")
	}
	failedToken := tokenFor(failedEmail, "/set-password")
	post("/v1/auth/password-setup/confirm", map[string]string{"token": failedToken, "newPassword": password}, 400)
	var revoked int
	if err := h.pool.QueryRow(h.ctx, `SELECT count(*) FROM auth.one_time_secrets WHERE user_id=$1 AND purpose='password_setup' AND status='revoked' AND revocation_reason='notification_delivery_failed'`, failedPrincipal.User.ID).Scan(&revoked); err != nil || revoked != 1 {
		t.Fatal("undelivered setup was not revoked")
	}
	h.assertSensitiveValuesAbsentFromLogs(t)
}

func TestIdentitySetupRequestOfflineAgainstPostgreSQL(t *testing.T) {
	h := newIdentityE2EHarness(t) // Older/no-setup adapter must fail closed.
	response := h.requestJSON(t, h.newClient(t), "POST", "/v1/auth/password-setup/request", map[string]string{"email": identityE2EStudentEmail}, "")
	response.assertStatus(t, 503)
	var n int
	if err := h.pool.QueryRow(h.ctx, `SELECT count(*) FROM auth.one_time_secrets WHERE purpose='password_setup'`).Scan(&n); err != nil || n != 0 {
		t.Fatal("offline adapter issued setup token")
	}
}
