package httpapi

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHealth(t *testing.T) {
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/healthz", nil)

	health(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusOK)
	}
	if got := recorder.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", got)
	}
	if got := recorder.Body.String(); got != "{\"status\":\"ok\"}\n" {
		t.Errorf("body = %q, want health response", got)
	}
}

func TestRequestIDPreservesCallerValue(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	handler := requestID(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := requestIDFromContext(r.Context()); got != "request-123" {
			t.Errorf("request ID in context = %q, want request-123", got)
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set("X-Request-ID", "request-123")

	requestLogger(logger, handler).ServeHTTP(recorder, request)

	if got := recorder.Header().Get("X-Request-ID"); got != "request-123" {
		t.Errorf("X-Request-ID = %q, want request-123", got)
	}
}

type readinessCheckerFunc func(ctx context.Context) error

func (fn readinessCheckerFunc) Check(ctx context.Context) error {
	return fn(ctx)
}

func TestReady(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	tests := []struct {
		name         string
		dependencies []DependencyCheck
		wantStatus   int
		wantBody     string
	}{
		{
			name: "all dependencies available",
			dependencies: []DependencyCheck{
				{
					Name:     "postgresql",
					Required: true,
					Checker: readinessCheckerFunc(
						func(context.Context) error { return nil },
					),
				},
				{
					Name: "redis",
					Checker: readinessCheckerFunc(
						func(context.Context) error { return nil },
					),
				},
			},
			wantStatus: http.StatusOK,
			wantBody: "{\"status\":\"ready\",\"dependencies\":" +
				"{\"postgresql\":\"available\",\"redis\":\"available\"}}\n",
		},
		{
			name: "required dependency unavailable",
			dependencies: []DependencyCheck{
				{
					Name:     "postgresql",
					Required: true,
					Checker: readinessCheckerFunc(
						func(context.Context) error {
							return errors.New("unavailable")
						},
					),
				},
			},
			wantStatus: http.StatusServiceUnavailable,
			wantBody: "{\"status\":\"not_ready\",\"dependencies\":" +
				"{\"postgresql\":\"unavailable\"}}\n",
		},
		{
			name: "optional dependency unavailable",
			dependencies: []DependencyCheck{
				{
					Name:     "postgresql",
					Required: true,
					Checker: readinessCheckerFunc(
						func(context.Context) error { return nil },
					),
				},
				{
					Name: "redis",
					Checker: readinessCheckerFunc(
						func(context.Context) error {
							return errors.New("unavailable")
						},
					),
				},
			},
			wantStatus: http.StatusOK,
			wantBody: "{\"status\":\"degraded\",\"dependencies\":" +
				"{\"postgresql\":\"available\",\"redis\":\"unavailable\"}}\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, "/readyz", nil)

			ready(logger, tt.dependencies...).ServeHTTP(recorder, request)

			if recorder.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", recorder.Code, tt.wantStatus)
			}
			if got := recorder.Body.String(); got != tt.wantBody {
				t.Errorf("body = %q, want %q", got, tt.wantBody)
			}
		})
	}
}
