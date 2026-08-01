package httpapi

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/gateway/ratelimit"
)

type limiterFunc func(
	ctx context.Context,
	key string,
	policy ratelimit.Policy,
) (ratelimit.Decision, error)

func (fn limiterFunc) Allow(
	ctx context.Context,
	key string,
	policy ratelimit.Policy,
) (ratelimit.Decision, error) {
	return fn(ctx, key, policy)
}

func TestRateLimitAllowsRequestAndSetsQuotaHeaders(t *testing.T) {
	t.Parallel()

	resetAt := time.Now().Add(time.Minute)
	policy := testRateLimitPolicy(ratelimit.FailClosed)
	handler := rateLimit(
		testLogger(),
		limiterFunc(func(
			_ context.Context,
			key string,
			gotPolicy ratelimit.Policy,
		) (ratelimit.Decision, error) {
			if key != "203.0.113.10" {
				t.Errorf("key = %q, want direct peer IP", key)
			}
			if gotPolicy != policy {
				t.Errorf("policy = %+v, want %+v", gotPolicy, policy)
			}
			return ratelimit.Decision{
				Allowed:   true,
				Limit:     3,
				Remaining: 2,
				ResetAt:   resetAt,
			}, nil
		}),
		policy,
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}),
	)

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/v1/resource", nil)
	request.RemoteAddr = "203.0.113.10:4321"
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want 204", recorder.Code)
	}
	if got := recorder.Header().Get(rateLimitHeaderLimit); got != "3" {
		t.Errorf("%s = %q, want 3", rateLimitHeaderLimit, got)
	}
	if got := recorder.Header().Get(rateLimitHeaderRemaining); got != "2" {
		t.Errorf("%s = %q, want 2", rateLimitHeaderRemaining, got)
	}
	if got := recorder.Header().Get(rateLimitHeaderReset); got != strconv.FormatInt(
		resetAt.Unix(),
		10,
	) {
		t.Errorf("%s = %q", rateLimitHeaderReset, got)
	}
}

func TestRateLimitRejectsExhaustedRequest(t *testing.T) {
	t.Parallel()

	handler := rateLimit(
		testLogger(),
		limiterFunc(func(
			context.Context,
			string,
			ratelimit.Policy,
		) (ratelimit.Decision, error) {
			return ratelimit.Decision{
				Limit:     3,
				Remaining: 0,
				ResetAt:   time.Now().Add(30 * time.Second),
			}, nil
		}),
		testRateLimitPolicy(ratelimit.FailClosed),
		http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			t.Fatal("downstream handler was called")
		}),
	)

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(
		recorder,
		httptest.NewRequest(http.MethodGet, "/v1/resource", nil),
	)

	if recorder.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429", recorder.Code)
	}
	retryAfter, err := strconv.Atoi(recorder.Header().Get("Retry-After"))
	if err != nil || retryAfter < 1 || retryAfter > 30 {
		t.Errorf("Retry-After = %q", recorder.Header().Get("Retry-After"))
	}
	if got := recorder.Body.String(); got != "{\"error\":{\"code\":"+
		"\"RATE_LIMIT_EXCEEDED\",\"message\":\"Too many requests. Retry later.\"}}\n" {
		t.Errorf("body = %q", got)
	}
}

func TestRateLimitFailurePolicy(t *testing.T) {
	t.Parallel()

	redisErr := errors.New("Redis unavailable")
	tests := []struct {
		name           string
		failureMode    ratelimit.FailureMode
		wantStatus     int
		wantDownstream bool
	}{
		{
			name:           "fail open",
			failureMode:    ratelimit.FailOpen,
			wantStatus:     http.StatusNoContent,
			wantDownstream: true,
		},
		{
			name:        "fail closed",
			failureMode: ratelimit.FailClosed,
			wantStatus:  http.StatusServiceUnavailable,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			called := false
			handler := rateLimit(
				testLogger(),
				limiterFunc(func(
					context.Context,
					string,
					ratelimit.Policy,
				) (ratelimit.Decision, error) {
					return ratelimit.Decision{}, redisErr
				}),
				testRateLimitPolicy(tt.failureMode),
				http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					called = true
					w.WriteHeader(http.StatusNoContent)
				}),
			)
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(
				recorder,
				httptest.NewRequest(http.MethodGet, "/v1/resource", nil),
			)

			if recorder.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", recorder.Code, tt.wantStatus)
			}
			if called != tt.wantDownstream {
				t.Errorf("downstream called = %t", called)
			}
		})
	}
}

func TestRateLimitExemptsOperationalProbesAndPaystackWebhook(t *testing.T) {
	t.Parallel()

	limiterCalls := 0
	handler := rateLimit(
		testLogger(),
		limiterFunc(func(
			context.Context,
			string,
			ratelimit.Policy,
		) (ratelimit.Decision, error) {
			limiterCalls++
			return ratelimit.Decision{}, errors.New("must not be called")
		}),
		testRateLimitPolicy(ratelimit.FailClosed),
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}),
	)

	for _, path := range []string{"/healthz", "/readyz", "/metrics", paystackWebhookPath} {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(
			recorder,
			httptest.NewRequest(http.MethodGet, path, nil),
		)
		if recorder.Code != http.StatusNoContent {
			t.Errorf("%s status = %d, want 204", path, recorder.Code)
		}
	}
	if limiterCalls != 0 {
		t.Errorf("limiter calls = %d, want 0", limiterCalls)
	}
}

func TestServerAppliesRateLimitToPublicTraffic(t *testing.T) {
	t.Parallel()

	server := NewServer(
		8080,
		testLogger(),
		WithRateLimiter(
			limiterFunc(func(
				context.Context,
				string,
				ratelimit.Policy,
			) (ratelimit.Decision, error) {
				return ratelimit.Decision{
					Limit:     1,
					Remaining: 0,
					ResetAt:   time.Now().Add(time.Minute),
				}, nil
			}),
			testRateLimitPolicy(ratelimit.FailClosed),
		),
	)

	publicRecorder := httptest.NewRecorder()
	server.httpServer.Handler.ServeHTTP(
		publicRecorder,
		httptest.NewRequest(http.MethodGet, "/v1/not-found", nil),
	)
	if publicRecorder.Code != http.StatusTooManyRequests {
		t.Errorf("public status = %d, want 429", publicRecorder.Code)
	}

	healthRecorder := httptest.NewRecorder()
	server.httpServer.Handler.ServeHTTP(
		healthRecorder,
		httptest.NewRequest(http.MethodGet, "/healthz", nil),
	)
	if healthRecorder.Code != http.StatusOK {
		t.Errorf("health status = %d, want 200", healthRecorder.Code)
	}
}

func testRateLimitPolicy(failureMode ratelimit.FailureMode) ratelimit.Policy {
	return ratelimit.Policy{
		Name:        "public",
		Limit:       3,
		Window:      time.Minute,
		FailureMode: failureMode,
	}
}

func testLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
}
