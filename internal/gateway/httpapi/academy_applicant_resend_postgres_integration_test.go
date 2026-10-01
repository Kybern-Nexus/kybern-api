package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/identitynotification"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/notification/resend"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

func TestApplicantAccessResendJourneyAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	db := testDatabase.OpenPool(t)

	recovery, err := identity.NewPostgreSQLRecoveryService(db, identity.DefaultRecoveryConfig())
	if err != nil {
		t.Fatalf("construct recovery service: %v", err)
	}
	access, err := identity.NewPostgreSQLApplicantAccessService(db, recovery)
	if err != nil {
		t.Fatalf("construct applicant access service: %v", err)
	}

	var (
		mu      sync.Mutex
		message struct {
			To   []string
			Text string
		}
	)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/emails" ||
			r.Header.Get("Authorization") != "Bearer re_synthetic_applicant_test" {
			t.Error("invalid Resend request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var received struct {
			To   []string
			Text string
		}
		if err := json.NewDecoder(r.Body).Decode(&received); err != nil {
			t.Errorf("decode Resend request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mu.Lock()
		message = received
		mu.Unlock()
		_, _ = io.WriteString(w, `{"id":"c1111111-1111-4111-8111-111111111111"}`)
	}))
	defer provider.Close()
	providerURL, err := url.Parse(provider.URL)
	if err != nil {
		t.Fatalf("parse provider URL: %v", err)
	}
	sender, err := resend.New(resend.Config{
		APIKey:         "re_synthetic_applicant_test",
		From:           "Kybern Academy <academy@example.test>",
		ActionBaseURL:  "http://localhost:3000",
		AllowLocalHTTP: true,
	}, &http.Client{Transport: identityResendTestTransport{target: providerURL}})
	if err != nil {
		t.Fatalf("construct Resend sender: %v", err)
	}
	delivery, err := identitynotification.New(sender)
	if err != nil {
		t.Fatalf("construct applicant delivery: %v", err)
	}

	policy, err := NewBrowserPolicy(BrowserPolicyConfig{
		Environment: "test", SessionCookie: "kybern_applicant_resend_session",
		SameSite: "Lax", TrustedOrigins: []string{"http://localhost:3000"},
	})
	if err != nil {
		t.Fatalf("construct browser policy: %v", err)
	}
	api := newAcademyAPIForTest(t, &academyAPIStub{})
	if err := api.ConfigureApplicantAccess(policy, access, delivery); err != nil {
		t.Fatalf("configure applicant access: %v", err)
	}
	mux := http.NewServeMux()
	if err := api.Register(mux); err != nil {
		t.Fatalf("register Academy API: %v", err)
	}

	request := httptest.NewRequest(http.MethodPost, "/v1/academy/application-access/request", strings.NewReader(`{"email":"learner@example.com"}`))
	request.Header.Set("Content-Type", "application/json")
	requested := httptest.NewRecorder()
	mux.ServeHTTP(requested, request)
	if requested.Code != http.StatusAccepted {
		t.Fatalf("request applicant access = %d %s", requested.Code, requested.Body.String())
	}

	mu.Lock()
	received := message
	mu.Unlock()
	if len(received.To) != 1 || received.To[0] != "learner@example.com" {
		t.Fatalf("Resend recipient = %#v", received.To)
	}
	var link string
	for _, line := range strings.Split(received.Text, "\n") {
		if strings.HasPrefix(line, "http://") {
			link = line
			break
		}
	}
	actionURL, err := url.Parse(link)
	if err != nil || actionURL.Host != "localhost:3000" || actionURL.Path != "/apply/confirm" || actionURL.RawQuery != "" {
		t.Fatalf("applicant action URL = %q", link)
	}
	fragment, err := url.ParseQuery(actionURL.Fragment)
	if err != nil || fragment.Get("token") == "" {
		t.Fatalf("applicant action token missing from %q", link)
	}

	confirm := httptest.NewRequest(http.MethodPost, "/v1/academy/application-access/confirm", bytes.NewBufferString(`{"token":"`+fragment.Get("token")+`"}`))
	confirm.Header.Set("Content-Type", "application/json")
	confirmed := httptest.NewRecorder()
	mux.ServeHTTP(confirmed, confirm)
	if confirmed.Code != http.StatusOK || !strings.Contains(confirmed.Body.String(), `"csrfToken"`) {
		t.Fatalf("confirm applicant access = %d %s", confirmed.Code, confirmed.Body.String())
	}
	if len(confirmed.Result().Cookies()) != 1 || confirmed.Result().Cookies()[0].Name != DefaultLocalApplicantCookieName {
		t.Fatalf("applicant cookie = %#v", confirmed.Result().Cookies())
	}

}
