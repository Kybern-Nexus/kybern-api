package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Kybern-Nexus/kybern-api/internal/content"
	gatewayauth "github.com/Kybern-Nexus/kybern-api/internal/gateway/auth"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

func TestContentHTTPAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	db := testDatabase.OpenPool(t)
	service, err := content.NewPostgreSQLService(db, contentHTTPAuthorizer{})
	if err != nil {
		t.Fatalf("Content service: %v", err)
	}
	actor := "d1000000-0000-4000-8000-000000000001"
	middleware := newTestSessionMiddleware(t, &bytes.Buffer{}, &sessionVerifierStub{principal: gatewayauth.Principal{UserID: actor, SessionID: sessionMiddlewareSessionID}})
	api, err := NewContentAPI(slog.Default(), middleware, service)
	if err != nil {
		t.Fatalf("NewContentAPI() error = %v", err)
	}
	mux := http.NewServeMux()
	if err := api.Register(mux); err != nil {
		t.Fatalf("Register() error = %v", err)
	}

	missing := serveContentRequest(mux, http.MethodGet, "/v1/content/profile", "", nil, "")
	if missing.Code != http.StatusNotFound {
		t.Fatalf("empty public profile = %d %s", missing.Code, missing.Body.String())
	}
	unauthenticated := serveContentRequest(mux, http.MethodPut, "/v1/admin/content/profile", `{}`, nil, "")
	if unauthenticated.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated profile replacement = %d %s", unauthenticated.Code, unauthenticated.Body.String())
	}
	cookie := &http.Cookie{Name: DefaultLocalSessionCookieName, Value: testSessionSecret}
	profileBody := `{"expectedVersion":0,"bio":"I build secure production systems.","avatarUrl":"https://cdn.example.test/avatar.webp","publicEmail":"hello@example.test","phone":"+234 800 000 0000","whatsappNumber":"+234 800 000 0000","location":"Lagos, Nigeria","githubUrl":"https://github.com/example","linkedInUrl":"https://linkedin.com/in/example","twitterUrl":"https://x.com/example","experiences":[{"role":"Platform Engineer","company":"Kybern","startedOn":"2024-01-01","endedOn":null,"isCurrent":true,"workType":"Full-time","locationType":"Remote","location":"Lagos","description":"Builds reliable systems."}],"education":[],"certifications":[{"name":"Cloud Architect","issuedYear":2025}],"skills":["Go","PostgreSQL"]}`
	profile := serveContentRequest(mux, http.MethodPut, "/v1/admin/content/profile", profileBody, cookie, testCSRFSecret)
	if profile.Code != http.StatusOK || !strings.Contains(profile.Body.String(), `"version":1`) || !strings.Contains(profile.Body.String(), `"role":"Platform Engineer"`) {
		t.Fatalf("replace profile = %d %s", profile.Code, profile.Body.String())
	}
	publicProfile := serveContentRequest(mux, http.MethodGet, "/v1/content/profile", "", nil, "")
	if publicProfile.Code != http.StatusOK || !strings.Contains(publicProfile.Body.String(), `"publicEmail":"hello@example.test"`) || strings.Contains(publicProfile.Body.String(), "createdByUserId") || strings.Contains(publicProfile.Body.String(), `"version"`) {
		t.Fatalf("public profile = %d %s", publicProfile.Code, publicProfile.Body.String())
	}

	projectBody := `{"slug":"secure-delivery","title":"Secure Delivery","summary":"A secure delivery platform.","description":"A production case study with measurable outcomes.","tags":["Go","PostgreSQL"],"repositoryUrl":"https://github.com/example/secure-delivery","caseStudyUrl":"https://example.test/projects/secure-delivery","liveUrl":"https://secure-delivery.example.test","coverImageUrl":"https://cdn.example.test/secure-delivery.webp","displayOrder":10,"featured":true}`
	created := serveContentRequest(mux, http.MethodPost, "/v1/admin/content/projects", projectBody, cookie, testCSRFSecret)
	if created.Code != http.StatusCreated || !strings.Contains(created.Body.String(), `"status":"draft"`) {
		t.Fatalf("create project = %d %s", created.Code, created.Body.String())
	}
	projectID := contentResponseString(t, created.Body.Bytes(), "data", "id")
	publicDrafts := serveContentRequest(mux, http.MethodGet, "/v1/content/projects?limit=20&offset=0", "", nil, "")
	if publicDrafts.Code != http.StatusOK || !strings.Contains(publicDrafts.Body.String(), `"total":0`) || strings.Contains(publicDrafts.Body.String(), "Secure Delivery") {
		t.Fatalf("public draft list = %d %s", publicDrafts.Code, publicDrafts.Body.String())
	}
	published := serveContentRequest(mux, http.MethodPost, "/v1/admin/content/projects/"+projectID+"/publish", `{"expectedVersion":1}`, cookie, testCSRFSecret)
	if published.Code != http.StatusOK || !strings.Contains(published.Body.String(), `"status":"published"`) || !strings.Contains(published.Body.String(), `"version":2`) {
		t.Fatalf("publish project = %d %s", published.Code, published.Body.String())
	}
	publicProjects := serveContentRequest(mux, http.MethodGet, "/v1/content/projects?limit=20&offset=0", "", nil, "")
	if publicProjects.Code != http.StatusOK || !strings.Contains(publicProjects.Body.String(), `"total":1`) || !strings.Contains(publicProjects.Body.String(), `"slug":"secure-delivery"`) || strings.Contains(publicProjects.Body.String(), `"status"`) {
		t.Fatalf("public projects = %d %s", publicProjects.Code, publicProjects.Body.String())
	}
	detail := serveContentRequest(mux, http.MethodGet, "/v1/content/projects/secure-delivery", "", nil, "")
	if detail.Code != http.StatusOK || !strings.Contains(detail.Body.String(), "production case study") {
		t.Fatalf("public project detail = %d %s", detail.Code, detail.Body.String())
	}
	updateWhilePublished := serveContentRequest(mux, http.MethodPut, "/v1/admin/content/projects/"+projectID, `{"expectedVersion":2,"project":`+projectBody+`}`, cookie, testCSRFSecret)
	if updateWhilePublished.Code != http.StatusConflict {
		t.Fatalf("published update = %d %s", updateWhilePublished.Code, updateWhilePublished.Body.String())
	}
	unpublished := serveContentRequest(mux, http.MethodPost, "/v1/admin/content/projects/"+projectID+"/unpublish", `{"expectedVersion":2}`, cookie, testCSRFSecret)
	if unpublished.Code != http.StatusOK || !strings.Contains(unpublished.Body.String(), `"status":"unpublished"`) {
		t.Fatalf("unpublish project = %d %s", unpublished.Code, unpublished.Body.String())
	}
	missingPublic := serveContentRequest(mux, http.MethodGet, "/v1/content/projects/secure-delivery", "", nil, "")
	if missingPublic.Code != http.StatusNotFound {
		t.Fatalf("unpublished public project = %d %s", missingPublic.Code, missingPublic.Body.String())
	}
	administration := serveContentRequest(mux, http.MethodGet, "/v1/admin/content/projects?status=unpublished", "", cookie, "")
	if administration.Code != http.StatusOK || !strings.Contains(administration.Body.String(), `"total":1`) || !strings.Contains(administration.Body.String(), `"status":"unpublished"`) {
		t.Fatalf("administration project list = %d %s", administration.Code, administration.Body.String())
	}
}

func serveContentRequest(handler http.Handler, method, path, body string, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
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

func contentResponseString(t *testing.T, body []byte, keys ...string) string {
	t.Helper()
	var value any
	if err := json.Unmarshal(body, &value); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	for _, key := range keys {
		value = value.(map[string]any)[key]
	}
	result, ok := value.(string)
	if !ok || result == "" {
		t.Fatalf("response path %v = %#v", keys, value)
	}
	return result
}

type contentHTTPAuthorizer struct{}

func (contentHTTPAuthorizer) HasPermission(context.Context, content.UserID, string) (bool, error) {
	return true, nil
}
