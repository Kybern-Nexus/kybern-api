package httpapi

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/trace"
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
	if got := recorder.Body.String(); got != "{\"data\":{\"status\":\"ok\"}}\n" {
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

func TestRequestLoggerIncludesTraceContext(t *testing.T) {
	var output bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&output, nil))
	traceID, err := trace.TraceIDFromHex("4bf92f3577b34da6a3ce929d0e0e4736")
	if err != nil {
		t.Fatalf("parse trace ID: %v", err)
	}
	spanID, err := trace.SpanIDFromHex("00f067aa0ba902b7")
	if err != nil {
		t.Fatalf("parse span ID: %v", err)
	}
	spanContext := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID: traceID,
		SpanID:  spanID,
	})
	ctx := trace.ContextWithSpanContext(context.Background(), spanContext)
	ctx = context.WithValue(ctx, requestIDKey, "request-123")

	requestLogger(
		logger,
		http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusNoContent)
		}),
	).ServeHTTP(
		httptest.NewRecorder(),
		httptest.NewRequest(http.MethodGet, "/healthz", nil).WithContext(ctx),
	)

	for _, want := range []string{
		"request_id=request-123",
		"trace_id=4bf92f3577b34da6a3ce929d0e0e4736",
		"span_id=00f067aa0ba902b7",
	} {
		if !strings.Contains(output.String(), want) {
			t.Errorf("request log does not contain %q: %s", want, output.String())
		}
	}
}

type testTelemetry struct {
	metrics http.Handler
}

func (telemetry testTelemetry) WrapHTTPHandler(
	_ string,
	next http.Handler,
) http.Handler {
	return next
}

func (telemetry testTelemetry) MetricsHandler() http.Handler {
	return telemetry.metrics
}

func TestServerExposesConfiguredMetrics(t *testing.T) {
	server := NewServer(
		8080,
		slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)),
		WithTelemetry(testTelemetry{metrics: http.HandlerFunc(func(
			w http.ResponseWriter,
			_ *http.Request,
		) {
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte("kybern_test_metric 1\n"))
		})}),
	)

	recorder := httptest.NewRecorder()
	server.httpServer.Handler.ServeHTTP(
		recorder,
		httptest.NewRequest(http.MethodGet, "/metrics", nil),
	)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusOK)
	}
	if recorder.Body.String() != "kybern_test_metric 1\n" {
		t.Errorf("metrics body = %q", recorder.Body.String())
	}
	if recorder.Header().Get("X-Request-ID") == "" {
		t.Error("X-Request-ID is empty")
	}

	methodRecorder := httptest.NewRecorder()
	server.httpServer.Handler.ServeHTTP(
		methodRecorder,
		httptest.NewRequest(http.MethodPost, "/metrics", nil),
	)
	if methodRecorder.Code != http.StatusMethodNotAllowed {
		t.Errorf(
			"unsupported method status = %d, want %d",
			methodRecorder.Code,
			http.StatusMethodNotAllowed,
		)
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
			wantBody: "{\"data\":{\"status\":\"ready\",\"dependencies\":" +
				"{\"postgresql\":\"available\",\"redis\":\"available\"}}}\n",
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
			wantBody: "{\"error\":{\"code\":\"SERVICE_NOT_READY\"," +
				"\"message\":\"Required dependencies are unavailable.\"," +
				"\"details\":{\"status\":\"not_ready\",\"dependencies\":" +
				"{\"postgresql\":\"unavailable\"}}}}\n",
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
			wantBody: "{\"data\":{\"status\":\"degraded\",\"dependencies\":" +
				"{\"postgresql\":\"available\",\"redis\":\"unavailable\"}}}\n",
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

func TestServerReturnsStandardRoutingErrors(t *testing.T) {
	t.Parallel()

	server := NewServer(8080, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	tests := []struct {
		name       string
		method     string
		path       string
		wantStatus int
		wantAllow  string
		wantBody   string
	}{
		{
			name:       "not found",
			method:     http.MethodGet,
			path:       "/v1/missing",
			wantStatus: http.StatusNotFound,
			wantBody:   "{\"error\":{\"code\":\"NOT_FOUND\",\"message\":\"The requested resource was not found.\"}}\n",
		},
		{
			name:       "method not allowed",
			method:     http.MethodPost,
			path:       "/healthz",
			wantStatus: http.StatusMethodNotAllowed,
			wantAllow:  http.MethodGet,
			wantBody:   "{\"error\":{\"code\":\"METHOD_NOT_ALLOWED\",\"message\":\"The request method is not allowed for this resource.\"}}\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			server.httpServer.Handler.ServeHTTP(
				recorder,
				httptest.NewRequest(tt.method, tt.path, nil),
			)

			assertJSONResponse(t, recorder, tt.wantStatus, tt.wantBody)
			if got := recorder.Header().Get("Allow"); got != tt.wantAllow {
				t.Errorf("Allow = %q, want %q", got, tt.wantAllow)
			}
		})
	}
}

func TestRecovererReturnsStandardInternalError(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	handler := requestID(recoverer(logger, http.HandlerFunc(func(
		http.ResponseWriter,
		*http.Request,
	) {
		panic("boom")
	})))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(
		recorder,
		httptest.NewRequest(http.MethodGet, "/panic", nil),
	)

	assertJSONResponse(
		t,
		recorder,
		http.StatusInternalServerError,
		"{\"error\":{\"code\":\"INTERNAL_ERROR\",\"message\":\"An unexpected error occurred.\"}}\n",
	)
	if recorder.Header().Get("X-Request-ID") == "" {
		t.Error("X-Request-ID is empty")
	}
}
