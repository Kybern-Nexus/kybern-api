package publiccache

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestCacheMissHitAndConditionalRequest(t *testing.T) {
	store := newMemoryStore()
	cache := newTestCache(t, store)
	calls := 0
	handler := cache.Handler(GroupProfile, func(*http.Request) string { return "profile:v1" }, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"data":{"name":"Kybern"}}`+"\n")
	}))

	miss := serve(handler, "")
	if miss.Code != http.StatusOK || miss.Header().Get("Cache-Status") != "Kybern; fwd=uri-miss; stored" {
		t.Fatalf("miss = %d, cache-status %q", miss.Code, miss.Header().Get("Cache-Status"))
	}
	etag := miss.Header().Get("ETag")
	if etag == "" || miss.Header().Get("Cache-Control") != "public, max-age=30, must-revalidate" {
		t.Fatalf("cache headers = %#v", miss.Header())
	}
	hit := serve(handler, "")
	if hit.Code != http.StatusOK || hit.Body.String() != miss.Body.String() || hit.Header().Get("Cache-Status") != "Kybern; hit" || calls != 1 {
		t.Fatalf("hit = %d %q calls=%d headers=%#v", hit.Code, hit.Body.String(), calls, hit.Header())
	}
	notModified := serve(handler, "W/"+etag)
	if notModified.Code != http.StatusNotModified || notModified.Body.Len() != 0 || calls != 1 {
		t.Fatalf("conditional = %d %q calls=%d", notModified.Code, notModified.Body.String(), calls)
	}
}

func TestCacheOnlyStoresSuccessfulResponses(t *testing.T) {
	store := newMemoryStore()
	cache := newTestCache(t, store)
	handler := cache.Handler(GroupProfile, func(*http.Request) string { return "missing" }, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, "missing")
	}))
	response := serve(handler, "")
	if response.Code != http.StatusNotFound || response.Header().Get("Cache-Control") != "no-store" ||
		response.Header().Get("Cache-Status") != "Kybern; fwd=uri-miss; fwd-status=404" || len(store.records) != 0 {
		t.Fatalf("response = %d headers=%#v records=%d", response.Code, response.Header(), len(store.records))
	}
}

func TestCacheFailsOpenWhenStoreIsUnavailable(t *testing.T) {
	store := newMemoryStore()
	store.lookupError = errors.New("offline")
	cache := newTestCache(t, store)
	handler := cache.Handler(GroupProfile, func(*http.Request) string { return "profile:v1" }, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "fresh")
	}))
	response := serve(handler, "")
	if response.Code != http.StatusOK || response.Body.String() != "fresh" || !strings.Contains(response.Header().Get("Cache-Status"), "redis-error") {
		t.Fatalf("response = %d %q headers=%#v", response.Code, response.Body.String(), response.Header())
	}
}

func TestCacheProvidesValidatorsWhenRedisIsDisabled(t *testing.T) {
	cache, err := New(slog.New(slog.NewTextHandler(io.Discard, nil)), Config{TTL: time.Minute, ClientMaxAge: 30 * time.Second})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	calls := 0
	handler := cache.Handler(GroupProfile, func(*http.Request) string { return "profile:v1" }, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		_, _ = io.WriteString(w, "fresh")
	}))
	first := serve(handler, "")
	conditional := serve(handler, first.Header().Get("ETag"))
	if first.Code != http.StatusOK || conditional.Code != http.StatusNotModified || conditional.Body.Len() != 0 || calls != 2 {
		t.Fatalf("disabled cache responses = %d/%d calls=%d", first.Code, conditional.Code, calls)
	}
	if !strings.Contains(first.Header().Get("Cache-Status"), "redis-disabled") {
		t.Fatalf("Cache-Status = %q", first.Header().Get("Cache-Status"))
	}
}

func TestCacheDoesNotShareResponseWhenGenerationChanges(t *testing.T) {
	store := newMemoryStore()
	store.rejectWrites = true
	cache := newTestCache(t, store)
	handler := cache.Handler(GroupProfile, func(*http.Request) string { return "profile:v1" }, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "fresh")
	}))
	response := serve(handler, StrongETag([]byte("fresh")))
	if response.Code != http.StatusOK || response.Header().Get("Cache-Control") != "no-store" ||
		!strings.Contains(response.Header().Get("Cache-Status"), "generation-changed") {
		t.Fatalf("raced response = %d headers=%#v", response.Code, response.Header())
	}
}

func TestCanonicalKeysAndValidators(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/v1/content/projects?offset=0&limit=20&ignored=secret", nil)
	if got := CanonicalPageKey("projects:v1", request); got != "projects:v1?limit=20&offset=0" {
		t.Fatalf("canonical key = %q", got)
	}
	invalid := httptest.NewRequest(http.MethodGet, "/v1/content/projects?limit=-1", nil)
	if got := CanonicalPageKey("projects:v1", invalid); got == "projects:v1?limit=20&offset=0" || !strings.Contains(got, "?invalid=") {
		t.Fatalf("invalid query key = %q", got)
	}
	if len(HashKey("private raw key")) != 64 || HashKey("private raw key") == "private raw key" {
		t.Fatal("cache key was not irreversibly normalized")
	}
	etag := StrongETag([]byte("payload"))
	if !MatchesIfNoneMatch(`"other", `+etag, etag) || MatchesIfNoneMatch(`"other"`, etag) {
		t.Fatal("If-None-Match comparison is incorrect")
	}
}

func TestCachePreservesOuterEdgeHeaders(t *testing.T) {
	cache, err := New(slog.New(slog.NewTextHandler(io.Discard, nil)), Config{TTL: time.Minute, ClientMaxAge: 30 * time.Second})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	handler := cache.Handler(GroupProfile, func(*http.Request) string { return "profile:v1" }, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, "{}")
	}))
	recorder := httptest.NewRecorder()
	recorder.Header().Set("X-Request-ID", "request-1")
	recorder.Header().Set("Cache-Control", "no-store")
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/", nil))
	if recorder.Header().Get("X-Request-ID") != "request-1" || recorder.Header().Get("Cache-Control") != "public, max-age=30, must-revalidate" {
		t.Fatalf("edge headers = %#v", recorder.Header())
	}
}

func newTestCache(t *testing.T, store Store) *Cache {
	t.Helper()
	cache, err := New(slog.New(slog.NewTextHandler(io.Discard, nil)), Config{TTL: time.Minute, ClientMaxAge: 30 * time.Second})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if err := cache.SetStore(store); err != nil {
		t.Fatalf("SetStore() error = %v", err)
	}
	return cache
}

func serve(handler http.Handler, ifNoneMatch string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set("If-None-Match", ifNoneMatch)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

type memoryStore struct {
	generation   int64
	records      map[string]Record
	lookupError  error
	rejectWrites bool
}

func newMemoryStore() *memoryStore { return &memoryStore{records: make(map[string]Record)} }

func (store *memoryStore) Lookup(_ context.Context, group, hash string) (Record, bool, error) {
	if store.lookupError != nil {
		return Record{}, false, store.lookupError
	}
	record, found := store.records[group+":"+hash]
	if !found || record.Generation != store.generation {
		return Record{Generation: store.generation}, false, nil
	}
	return record, true, nil
}

func (store *memoryStore) Put(_ context.Context, group, hash string, generation int64, payload []byte, _ time.Duration) (bool, error) {
	if generation != store.generation || store.rejectWrites {
		return false, nil
	}
	store.records[group+":"+hash] = Record{Generation: generation, Payload: append([]byte(nil), payload...)}
	return true, nil
}

func (store *memoryStore) Invalidate(context.Context, string) error {
	store.generation++
	return nil
}
