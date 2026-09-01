package httpapi

import (
	"bytes"
	"context"
	"encoding/base64"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Kybern-Nexus/kybern-api/internal/consulting"
	gatewayauth "github.com/Kybern-Nexus/kybern-api/internal/gateway/auth"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

func TestConsultingLeadHTTPAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	db := testDatabase.OpenPool(t)
	service, err := consulting.NewPostgreSQLLeadService(db)
	if err != nil {
		t.Fatal(err)
	}
	api, err := NewConsultingAPI(slog.Default(), service)
	if err != nil {
		t.Fatal(err)
	}
	actor := "65000000-0000-4000-8000-000000000301"
	authorizer := &consultingHTTPAuthorizer{allowed: false}
	administration, err := consulting.NewPostgreSQLAdministrationService(db, authorizer)
	if err != nil {
		t.Fatal(err)
	}
	middleware := newTestSessionMiddleware(t, &bytes.Buffer{}, &sessionVerifierStub{principal: gatewayauth.Principal{UserID: actor, SessionID: sessionMiddlewareSessionID}})
	if err := api.ConfigureAdministration(middleware, administration); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	if err := api.Register(mux); err != nil {
		t.Fatal(err)
	}
	key := consultingHTTPKey(0x51)
	body := `{"firstName":"Ada","lastName":"Lovelace","email":"Ada@Example.com","company":"Analytical Engines","role":"Founder","message":"We need help designing a reliable consulting platform."}`

	missingKey := serveConsultingRequest(mux, http.MethodPost, body, "")
	if missingKey.Code != http.StatusBadRequest || !strings.Contains(missingKey.Body.String(), "VALIDATION_FAILED") {
		t.Fatalf("missing key = %d %s", missingKey.Code, missingKey.Body.String())
	}
	created := serveConsultingRequest(mux, http.MethodPost, body, key)
	if created.Code != http.StatusCreated || !strings.Contains(created.Body.String(), `"status":"new"`) || !strings.Contains(created.Body.String(), `"replayed":false`) || strings.Contains(created.Body.String(), "example.com") {
		t.Fatalf("created = %d %s", created.Code, created.Body.String())
	}
	if created.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q", created.Header().Get("Cache-Control"))
	}
	leadID := contentResponseString(t, created.Body.Bytes(), "data", "id")
	cookie := &http.Cookie{Name: DefaultLocalSessionCookieName, Value: testSessionSecret}
	unauthenticated := serveConsultingAdministrationRequest(mux, http.MethodGet, "/v1/admin/consulting/leads", "", nil, "")
	if unauthenticated.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated list = %d %s", unauthenticated.Code, unauthenticated.Body.String())
	}
	forbidden := serveConsultingAdministrationRequest(mux, http.MethodGet, "/v1/admin/consulting/leads", "", cookie, "")
	if forbidden.Code != http.StatusForbidden || strings.Contains(forbidden.Body.String(), "example.com") {
		t.Fatalf("forbidden list = %d %s", forbidden.Code, forbidden.Body.String())
	}
	authorizer.allowed = true
	list := serveConsultingAdministrationRequest(mux, http.MethodGet, "/v1/admin/consulting/leads?status=new&assignedToUserId="+actor, "", cookie, "")
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), `"total":0`) {
		t.Fatalf("unassigned filtered list = %d %s", list.Code, list.Body.String())
	}
	list = serveConsultingAdministrationRequest(mux, http.MethodGet, "/v1/admin/consulting/leads?status=new", "", cookie, "")
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), `"total":1`) || !strings.Contains(list.Body.String(), "Ada@Example.com") {
		t.Fatalf("authorized list = %d %s", list.Code, list.Body.String())
	}
	detail := serveConsultingAdministrationRequest(mux, http.MethodGet, "/v1/admin/consulting/leads/"+leadID, "", cookie, "")
	if detail.Code != http.StatusOK || !strings.Contains(detail.Body.String(), `"notes":[]`) || !strings.Contains(detail.Body.String(), "reliable consulting") {
		t.Fatalf("lead detail = %d %s", detail.Code, detail.Body.String())
	}
	invalidTransition := serveConsultingAdministrationRequest(mux, http.MethodPost, "/v1/admin/consulting/leads/"+leadID+"/status", `{"status":"won","reason":"Cannot skip discovery.","expectedVersion":1}`, cookie, testCSRFSecret)
	if invalidTransition.Code != http.StatusConflict {
		t.Fatalf("invalid transition = %d %s", invalidTransition.Code, invalidTransition.Body.String())
	}
	assigned := serveConsultingAdministrationRequest(mux, http.MethodPut, "/v1/admin/consulting/leads/"+leadID+"/assignment", `{"assignedToUserId":"`+actor+`","reason":"Own discovery.","expectedVersion":1}`, cookie, testCSRFSecret)
	if assigned.Code != http.StatusOK || !strings.Contains(assigned.Body.String(), `"version":2`) || !strings.Contains(assigned.Body.String(), actor) {
		t.Fatalf("assigned lead = %d %s", assigned.Code, assigned.Body.String())
	}
	staleAssignment := serveConsultingAdministrationRequest(mux, http.MethodPut, "/v1/admin/consulting/leads/"+leadID+"/assignment", `{"assignedToUserId":null,"reason":"Stale unassignment.","expectedVersion":1}`, cookie, testCSRFSecret)
	if staleAssignment.Code != http.StatusConflict {
		t.Fatalf("stale assignment = %d %s", staleAssignment.Code, staleAssignment.Body.String())
	}
	note := serveConsultingAdministrationRequest(mux, http.MethodPost, "/v1/admin/consulting/leads/"+leadID+"/notes", `{"body":"Discovery call requested for Tuesday afternoon."}`, cookie, testCSRFSecret)
	if note.Code != http.StatusCreated || !strings.Contains(note.Body.String(), "Tuesday afternoon") {
		t.Fatalf("lead note = %d %s", note.Code, note.Body.String())
	}
	contacted := serveConsultingAdministrationRequest(mux, http.MethodPost, "/v1/admin/consulting/leads/"+leadID+"/status", `{"status":"contacted","reason":"Discovery call completed.","expectedVersion":2}`, cookie, testCSRFSecret)
	if contacted.Code != http.StatusOK || !strings.Contains(contacted.Body.String(), `"status":"contacted"`) || !strings.Contains(contacted.Body.String(), `"version":3`) {
		t.Fatalf("contacted lead = %d %s", contacted.Code, contacted.Body.String())
	}
	detail = serveConsultingAdministrationRequest(mux, http.MethodGet, "/v1/admin/consulting/leads/"+leadID, "", cookie, "")
	if detail.Code != http.StatusOK || !strings.Contains(detail.Body.String(), "Discovery call completed.") || !strings.Contains(detail.Body.String(), "Tuesday afternoon") || !strings.Contains(detail.Body.String(), "Own discovery.") {
		t.Fatalf("updated detail = %d %s", detail.Code, detail.Body.String())
	}
	replayed := serveConsultingRequest(mux, http.MethodPost, body, key)
	if replayed.Code != http.StatusOK || !strings.Contains(replayed.Body.String(), `"replayed":true`) {
		t.Fatalf("replayed = %d %s", replayed.Code, replayed.Body.String())
	}
	conflict := serveConsultingRequest(mux, http.MethodPost, strings.Replace(body, "reliable consulting", "secure consulting", 1), key)
	if conflict.Code != http.StatusConflict || !strings.Contains(conflict.Body.String(), "IDEMPOTENCY_CONFLICT") {
		t.Fatalf("conflict = %d %s", conflict.Code, conflict.Body.String())
	}
	unknown := serveConsultingRequest(mux, http.MethodPost, strings.Replace(body, "}", `,"unexpected":true}`, 1), consultingHTTPKey(0x52))
	if unknown.Code != http.StatusBadRequest {
		t.Fatalf("unknown field = %d %s", unknown.Code, unknown.Body.String())
	}
	oversized := serveConsultingRequest(mux, http.MethodPost, `{"firstName":"Ada","lastName":"Lovelace","email":"ada@example.com","message":"`+strings.Repeat("x", maximumConsultingRequestBytes)+`"}`, consultingHTTPKey(0x53))
	if oversized.Code != http.StatusBadRequest {
		t.Fatalf("oversized request = %d %s", oversized.Code, oversized.Body.String())
	}
	method := serveConsultingRequest(mux, http.MethodGet, "", "")
	if method.Code != http.StatusMethodNotAllowed || method.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("method = %d allow=%q %s", method.Code, method.Header().Get("Allow"), method.Body.String())
	}
}

func serveConsultingAdministrationRequest(handler http.Handler, method, path, body string, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		request.AddCookie(cookie)
	}
	if csrf != "" {
		request.Header.Set("Origin", "http://localhost:3000")
		request.Header.Set(CSRFHeaderName, csrf)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

type consultingHTTPAuthorizer struct{ allowed bool }

func (authorizer *consultingHTTPAuthorizer) HasPermission(context.Context, consulting.UserID, string) (bool, error) {
	return authorizer.allowed, nil
}

func serveConsultingRequest(handler http.Handler, method, body, key string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, "/v1/consulting/leads", strings.NewReader(body))
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		request.Header.Set(consultingIdempotencyHeader, key)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func consultingHTTPKey(value byte) string {
	raw := make([]byte, 32)
	for index := range raw {
		raw[index] = value
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}
