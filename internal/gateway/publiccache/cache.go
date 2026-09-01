// Package publiccache provides HTTP validators and optional distributed caching
// for responses that are intentionally safe to share between all callers.
package publiccache

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	GroupProfile  = "content-profile"
	GroupProjects = "content-projects"
)

var ErrInvalidCache = errors.New("invalid public response cache")

type Record struct {
	Payload    []byte
	Generation int64
}

// Store persists exact response bodies under the current generation. A Put
// must decline the write when Invalidate has advanced the generation since the
// preceding Lookup.
type Store interface {
	Lookup(context.Context, string, string) (Record, bool, error)
	Put(context.Context, string, string, int64, []byte, time.Duration) (bool, error)
	Invalidate(context.Context, string) error
}

type Config struct {
	TTL          time.Duration
	ClientMaxAge time.Duration
}

type Cache struct {
	logger       *slog.Logger
	ttl          time.Duration
	cacheControl string
	mu           sync.RWMutex
	store        Store
}

func New(logger *slog.Logger, config Config) (*Cache, error) {
	if logger == nil || config.TTL < time.Second || config.ClientMaxAge < time.Second ||
		config.ClientMaxAge > config.TTL {
		return nil, ErrInvalidCache
	}
	return &Cache{
		logger: logger,
		ttl:    config.TTL,
		cacheControl: fmt.Sprintf(
			"public, max-age=%d, must-revalidate",
			int64(config.ClientMaxAge/time.Second),
		),
	}, nil
}

// SetStore may be called during gateway assembly after optional Redis setup.
func (cache *Cache) SetStore(store Store) error {
	if cache == nil {
		return ErrInvalidCache
	}
	cache.mu.Lock()
	cache.store = store
	cache.mu.Unlock()
	return nil
}

func (cache *Cache) Handler(group string, key func(*http.Request) string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if cache == nil || key == nil || next == nil || !validGroup(group) {
			http.Error(w, "public cache is unavailable", http.StatusInternalServerError)
			return
		}
		keyHash := HashKey(key(r))
		store := cache.currentStore()
		var generation int64
		cacheStatus := "Kybern; fwd=uri-miss"
		if store != nil {
			record, found, err := store.Lookup(r.Context(), group, keyHash)
			if err != nil {
				cacheStatus += "; detail=redis-error"
				cache.logger.WarnContext(r.Context(), "Public cache read failed", "cache_group", group, "error", err)
			} else {
				generation = record.Generation
				if found {
					cache.serve(w, r, record.Payload, "Kybern; hit", true)
					return
				}
			}
		} else {
			cacheStatus += "; detail=redis-disabled"
		}

		captured := newResponseCapture()
		next.ServeHTTP(captured, r)
		if captured.status != http.StatusOK {
			copyHeader(w.Header(), captured.header)
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Cache-Status", fmt.Sprintf("%s; fwd-status=%d", cacheStatus, captured.status))
			w.WriteHeader(captured.status)
			_, _ = w.Write(captured.body.Bytes())
			return
		}

		shareable := true
		if store != nil && !strings.Contains(cacheStatus, "redis-error") {
			stored, err := store.Put(r.Context(), group, keyHash, generation, captured.body.Bytes(), cache.ttl)
			if err != nil {
				cacheStatus += "; detail=redis-write-error"
				cache.logger.WarnContext(r.Context(), "Public cache write failed", "cache_group", group, "error", err)
			} else if stored {
				cacheStatus += "; stored"
			} else {
				cacheStatus += "; detail=generation-changed"
				shareable = false
			}
		}
		cache.serveWithHeader(w, r, captured.header, captured.body.Bytes(), cacheStatus, shareable)
	})
}

func (cache *Cache) Invalidate(ctx context.Context, group string) error {
	if cache == nil || !validGroup(group) {
		return ErrInvalidCache
	}
	store := cache.currentStore()
	if store == nil {
		return nil
	}
	if err := store.Invalidate(ctx, group); err != nil {
		return fmt.Errorf("invalidate public cache group %s: %w", group, err)
	}
	return nil
}

func (cache *Cache) serve(w http.ResponseWriter, r *http.Request, payload []byte, status string, shareable bool) {
	cache.serveWithHeader(w, r, http.Header{"Content-Type": []string{"application/json"}}, payload, status, shareable)
}

func (cache *Cache) serveWithHeader(w http.ResponseWriter, r *http.Request, source http.Header, payload []byte, cacheStatus string, shareable bool) {
	copyHeader(w.Header(), source)
	etag := StrongETag(payload)
	cacheControl := cache.cacheControl
	if !shareable {
		cacheControl = "no-store"
	}
	w.Header().Set("Cache-Control", cacheControl)
	w.Header().Set("Cache-Status", cacheStatus)
	w.Header().Set("ETag", etag)
	if shareable && MatchesIfNoneMatch(r.Header.Get("If-None-Match"), etag) {
		w.Header().Del("Content-Length")
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(payload)
}

func (cache *Cache) currentStore() Store {
	cache.mu.RLock()
	defer cache.mu.RUnlock()
	return cache.store
}

func HashKey(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}

func StrongETag(payload []byte) string {
	digest := sha256.Sum256(payload)
	return `"` + hex.EncodeToString(digest[:]) + `"`
}

// If-None-Match uses weak comparison for GET even when the current validator
// is strong, so an optional W/ prefix is intentionally ignored.
func MatchesIfNoneMatch(value string, current string) bool {
	for _, candidate := range strings.Split(value, ",") {
		candidate = strings.TrimSpace(candidate)
		if candidate == "*" {
			return true
		}
		candidate = strings.TrimSpace(strings.TrimPrefix(candidate, "W/"))
		if candidate == current {
			return true
		}
	}
	return false
}

func validGroup(group string) bool {
	return group == GroupProfile || group == GroupProjects
}

type responseCapture struct {
	header      http.Header
	body        bytes.Buffer
	status      int
	wroteHeader bool
}

func newResponseCapture() *responseCapture {
	return &responseCapture{header: make(http.Header), status: http.StatusOK}
}

func (capture *responseCapture) Header() http.Header { return capture.header }

func (capture *responseCapture) WriteHeader(status int) {
	if capture.wroteHeader {
		return
	}
	capture.wroteHeader = true
	capture.status = status
}

func (capture *responseCapture) Write(payload []byte) (int, error) {
	if !capture.wroteHeader {
		capture.WriteHeader(http.StatusOK)
	}
	return capture.body.Write(payload)
}

func copyHeader(destination, source http.Header) {
	for name, values := range source {
		destination.Del(name)
		for _, value := range values {
			destination.Add(name, value)
		}
	}
}

func CanonicalPageKey(route string, r *http.Request) string {
	limit, offset := 20, 0
	query := r.URL.Query()
	if raw := query.Get("limit"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 1 || value > 100 {
			return route + "?invalid=" + HashKey(r.URL.RawQuery)
		}
		limit = value
	}
	if raw := query.Get("offset"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value < 0 || value > 1_000_000 {
			return route + "?invalid=" + HashKey(r.URL.RawQuery)
		}
		offset = value
	}
	return fmt.Sprintf("%s?limit=%d&offset=%d", route, limit, offset)
}
