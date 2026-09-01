package httpapi

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/content"
	gatewayauth "github.com/Kybern-Nexus/kybern-api/internal/gateway/auth"
	"github.com/Kybern-Nexus/kybern-api/internal/gateway/publiccache"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

func TestContentCacheMutationFreshnessAgainstRedis(t *testing.T) {
	database := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	db := database.OpenPool(t)
	service, err := content.NewPostgreSQLService(db, contentHTTPAuthorizer{})
	if err != nil {
		t.Fatalf("Content service: %v", err)
	}
	redis := integration.NewRedis(t)
	first := newCachedContentMux(t, service, redis.NewClient(t))
	second := newCachedContentMux(t, service, redis.NewClient(t))
	cookie := &http.Cookie{Name: DefaultLocalSessionCookieName, Value: testSessionSecret}

	profileV1 := `{"expectedVersion":0,"bio":"Version one profile.","avatarUrl":"https://cdn.example.test/avatar.webp","publicEmail":"hello@example.test","phone":"+234 800 000 0000","whatsappNumber":"+234 800 000 0000","location":"Lagos, Nigeria","githubUrl":"https://github.com/example","linkedInUrl":"https://linkedin.com/in/example","twitterUrl":"https://x.com/example","experiences":[],"education":[],"certifications":[],"skills":["Go"]}`
	replaced := serveContentRequest(first, http.MethodPut, "/v1/admin/content/profile", profileV1, cookie, testCSRFSecret)
	if replaced.Code != http.StatusOK {
		t.Fatalf("replace profile v1 = %d %s", replaced.Code, replaced.Body.String())
	}
	profileMiss := serveContentRequest(first, http.MethodGet, "/v1/content/profile", "", nil, "")
	profileHit := serveContentRequest(second, http.MethodGet, "/v1/content/profile", "", nil, "")
	if profileMiss.Code != http.StatusOK || profileHit.Code != http.StatusOK || profileHit.Body.String() != profileMiss.Body.String() ||
		profileMiss.Header().Get("Cache-Status") != "Kybern; fwd=uri-miss; stored" || profileHit.Header().Get("Cache-Status") != "Kybern; hit" {
		t.Fatalf("profile miss/hit = %d/%d statuses=%q/%q", profileMiss.Code, profileHit.Code, profileMiss.Header().Get("Cache-Status"), profileHit.Header().Get("Cache-Status"))
	}
	etagV1 := profileHit.Header().Get("ETag")
	conditionalRequest := serveContentConditional(second, "/v1/content/profile", etagV1)
	if conditionalRequest.Code != http.StatusNotModified || conditionalRequest.Body.Len() != 0 {
		t.Fatalf("conditional profile = %d %q", conditionalRequest.Code, conditionalRequest.Body.String())
	}

	profileV2 := `{"expectedVersion":1,"bio":"Version two profile.","avatarUrl":"https://cdn.example.test/avatar.webp","publicEmail":"hello@example.test","phone":"+234 800 000 0000","whatsappNumber":"+234 800 000 0000","location":"Lagos, Nigeria","githubUrl":"https://github.com/example","linkedInUrl":"https://linkedin.com/in/example","twitterUrl":"https://x.com/example","experiences":[],"education":[],"certifications":[],"skills":["Go","Redis"]}`
	replaced = serveContentRequest(second, http.MethodPut, "/v1/admin/content/profile", profileV2, cookie, testCSRFSecret)
	if replaced.Code != http.StatusOK {
		t.Fatalf("replace profile v2 = %d %s", replaced.Code, replaced.Body.String())
	}
	freshProfile := serveContentRequest(first, http.MethodGet, "/v1/content/profile", "", nil, "")
	if freshProfile.Code != http.StatusOK || !bytes.Contains(freshProfile.Body.Bytes(), []byte("Version two profile")) || freshProfile.Header().Get("ETag") == etagV1 || freshProfile.Header().Get("Cache-Status") == "Kybern; hit" {
		t.Fatalf("fresh profile = %d %s headers=%#v", freshProfile.Code, freshProfile.Body.String(), freshProfile.Header())
	}

	projectBody := `{"slug":"cache-safe","title":"Cache Safe","summary":"A cache-safe project.","description":"Verifies mutation-driven invalidation across gateways.","tags":["Go","Redis"],"repositoryUrl":"https://github.com/example/cache-safe","caseStudyUrl":"https://example.test/projects/cache-safe","liveUrl":"https://cache-safe.example.test","coverImageUrl":"https://cdn.example.test/cache-safe.webp","displayOrder":1,"featured":true}`
	created := serveContentRequest(first, http.MethodPost, "/v1/admin/content/projects", projectBody, cookie, testCSRFSecret)
	if created.Code != http.StatusCreated {
		t.Fatalf("create project = %d %s", created.Code, created.Body.String())
	}
	projectID := contentResponseString(t, created.Body.Bytes(), "data", "id")
	emptyList := serveContentRequest(second, http.MethodGet, "/v1/content/projects?offset=0&limit=20", "", nil, "")
	if emptyList.Code != http.StatusOK || !bytes.Contains(emptyList.Body.Bytes(), []byte(`"total":0`)) {
		t.Fatalf("empty list = %d %s", emptyList.Code, emptyList.Body.String())
	}
	invalidList := serveContentRequest(first, http.MethodGet, "/v1/content/projects?limit=-1&offset=0", "", nil, "")
	if invalidList.Code != http.StatusBadRequest || invalidList.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("invalid list after cache warmup = %d %s headers=%#v", invalidList.Code, invalidList.Body.String(), invalidList.Header())
	}
	updated := serveContentRequest(first, http.MethodPut, "/v1/admin/content/projects/"+projectID, `{"expectedVersion":1,"project":`+projectBody+`}`, cookie, testCSRFSecret)
	if updated.Code != http.StatusOK {
		t.Fatalf("update project = %d %s", updated.Code, updated.Body.String())
	}
	refreshedEmptyList := serveContentRequest(second, http.MethodGet, "/v1/content/projects?limit=20&offset=0", "", nil, "")
	if refreshedEmptyList.Code != http.StatusOK || refreshedEmptyList.Header().Get("Cache-Status") == "Kybern; hit" {
		t.Fatalf("post-update list = %d %s headers=%#v", refreshedEmptyList.Code, refreshedEmptyList.Body.String(), refreshedEmptyList.Header())
	}
	published := serveContentRequest(first, http.MethodPost, "/v1/admin/content/projects/"+projectID+"/publish", `{"expectedVersion":2}`, cookie, testCSRFSecret)
	if published.Code != http.StatusOK {
		t.Fatalf("publish = %d %s", published.Code, published.Body.String())
	}
	freshList := serveContentRequest(second, http.MethodGet, "/v1/content/projects?limit=20&offset=0&ignored=value", "", nil, "")
	if freshList.Code != http.StatusOK || !bytes.Contains(freshList.Body.Bytes(), []byte(`"slug":"cache-safe"`)) || freshList.Header().Get("Cache-Status") == "Kybern; hit" {
		t.Fatalf("fresh list = %d %s headers=%#v", freshList.Code, freshList.Body.String(), freshList.Header())
	}
	detail := serveContentRequest(first, http.MethodGet, "/v1/content/projects/cache-safe", "", nil, "")
	if detail.Code != http.StatusOK {
		t.Fatalf("detail = %d %s", detail.Code, detail.Body.String())
	}
	unpublished := serveContentRequest(second, http.MethodPost, "/v1/admin/content/projects/"+projectID+"/unpublish", `{"expectedVersion":3}`, cookie, testCSRFSecret)
	if unpublished.Code != http.StatusOK {
		t.Fatalf("unpublish = %d %s", unpublished.Code, unpublished.Body.String())
	}
	missing := serveContentRequest(first, http.MethodGet, "/v1/content/projects/cache-safe", "", nil, "")
	if missing.Code != http.StatusNotFound || missing.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("post-unpublish detail = %d %s headers=%#v", missing.Code, missing.Body.String(), missing.Header())
	}
}

func newCachedContentMux(t *testing.T, service ContentUseCases, redis publiccache.ScriptRunner) http.Handler {
	t.Helper()
	actor := "d1000000-0000-4000-8000-000000000001"
	middleware := newTestSessionMiddleware(t, &bytes.Buffer{}, &sessionVerifierStub{principal: gatewayauth.Principal{UserID: actor, SessionID: sessionMiddlewareSessionID}})
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	api, err := NewContentAPI(logger, middleware, service)
	if err != nil {
		t.Fatalf("NewContentAPI() error = %v", err)
	}
	cache, err := publiccache.New(logger, publiccache.Config{TTL: time.Minute, ClientMaxAge: 30 * time.Second})
	if err != nil {
		t.Fatalf("publiccache.New() error = %v", err)
	}
	store, err := publiccache.NewRedisStore(redis)
	if err != nil {
		t.Fatalf("NewRedisStore() error = %v", err)
	}
	if err := cache.SetStore(store); err != nil {
		t.Fatalf("SetStore() error = %v", err)
	}
	if err := api.ConfigurePublicCache(cache); err != nil {
		t.Fatalf("ConfigurePublicCache() error = %v", err)
	}
	mux := http.NewServeMux()
	if err := api.Register(mux); err != nil {
		t.Fatalf("Register() error = %v", err)
	}
	return mux
}

func serveContentConditional(handler http.Handler, path, etag string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, path, nil)
	request.Header.Set("If-None-Match", etag)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}
