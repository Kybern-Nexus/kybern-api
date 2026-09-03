package telemetry

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/baggage"
	"go.opentelemetry.io/otel/trace"
)

func TestRuntimePropagatesTraceContextAndExportsHTTPMetrics(t *testing.T) {
	runtime, err := New(context.Background(), Config{
		ServiceName: "telemetry-test",
		Environment: "test",
		ServerPort:  8080,
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	t.Cleanup(func() {
		if err := runtime.Shutdown(context.Background()); err != nil {
			t.Errorf("shutdown telemetry: %v", err)
		}
	})

	const incomingTraceID = "4bf92f3577b34da6a3ce929d0e0e4736"
	var handlerSpanContext trace.SpanContext
	var handlerBaggage string
	handler := runtime.WrapHTTPHandler(
		"telemetry-test-server",
		http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
			handlerSpanContext = trace.SpanContextFromContext(request.Context())
			handlerBaggage = baggage.FromContext(request.Context()).
				Member("tenant").Value()
			w.WriteHeader(http.StatusNoContent)
		}),
	)

	request := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	request.Host = "untrusted.example:8443"
	request.Header.Set(
		"traceparent",
		"00-"+incomingTraceID+"-00f067aa0ba902b7-01",
	)
	request.Header.Set("baggage", "tenant=academy")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusNoContent)
	}
	if !handlerSpanContext.IsValid() {
		t.Fatal("handler span context is invalid")
	}
	if got := handlerSpanContext.TraceID().String(); got != incomingTraceID {
		t.Errorf("trace ID = %q, want %q", got, incomingTraceID)
	}
	if got := handlerSpanContext.SpanID().String(); got == "00f067aa0ba902b7" {
		t.Error("server span ID reused the incoming parent span ID")
	}
	if handlerBaggage != "academy" {
		t.Errorf("handler baggage = %q, want academy", handlerBaggage)
	}
	runtime.RecordIdentitySecurity(
		context.Background(),
		"login",
		"failure",
		"invalid_credentials",
	)
	runtime.RecordBillingWebhook(context.Background(), "accepted", "processed")
	runtime.RecordWorkforceOperation(context.Background(), "assign_arm", "success", "completed")
	runtime.RecordWorkforceOperation(context.Background(), "unbounded_operation", "success", "completed")
	runtime.RecordBillingWebhook(context.Background(), "accepted", "unbounded_reason")
	runtime.RecordIdentitySecurity(
		context.Background(),
		"unbounded_operation_from_input",
		"failure",
		"unexpected",
	)

	metricsRecorder := httptest.NewRecorder()
	runtime.MetricsHandler().ServeHTTP(
		metricsRecorder,
		httptest.NewRequest(http.MethodGet, "/metrics", nil),
	)
	if metricsRecorder.Code != http.StatusOK {
		t.Fatalf("metrics status = %d, want %d", metricsRecorder.Code, http.StatusOK)
	}
	metricsBody, err := io.ReadAll(metricsRecorder.Result().Body)
	if err != nil {
		t.Fatalf("read metrics: %v", err)
	}
	for _, want := range []string{
		"http_server_request_duration_seconds",
		"go_goroutines",
		`server_address="telemetry-test"`,
		`server_port="8080"`,
		"target_info",
		"kybern_identity_security_operations_total",
		`identity_operation="login"`,
		`identity_outcome="failure"`,
		`identity_reason="invalid_credentials"`,
		"kybern_billing_webhook_operations_total",
		`billing_webhook_outcome="accepted"`,
		`billing_webhook_reason="processed"`,
		"kybern_workforce_operations_total",
		`workforce_operation="assign_arm"`,
		`workforce_outcome="success"`,
		`workforce_reason="completed"`,
	} {
		if !strings.Contains(string(metricsBody), want) {
			t.Errorf("metrics body does not contain %q", want)
		}
	}
	if strings.Contains(string(metricsBody), "untrusted.example") {
		t.Error("metrics body contains the untrusted request Host")
	}
	if strings.Contains(string(metricsBody), "unbounded_operation_from_input") {
		t.Error("metrics body contains a non-allow-listed Identity operation")
	}
	if strings.Contains(string(metricsBody), "unbounded_reason") {
		t.Error("metrics body contains a non-allow-listed Billing webhook reason")
	}
	if strings.Contains(string(metricsBody), "unbounded_operation") {
		t.Error("metrics body contains a non-allow-listed Workforce operation")
	}
	var identityMetricLine string
	for _, line := range strings.Split(string(metricsBody), "\n") {
		if strings.HasPrefix(line, "kybern_identity_security_operations_total{") {
			identityMetricLine = line
			break
		}
	}
	if identityMetricLine == "" {
		t.Fatal("Identity security metric sample is missing")
	}
	if strings.Contains(identityMetricLine, "otel_scope") {
		t.Errorf("Identity security metric contains scope labels: %s", identityMetricLine)
	}
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	tests := []struct {
		name    string
		ctx     context.Context
		config  Config
		wantErr string
	}{
		{
			name: "context",
			config: Config{
				ServiceName: "gateway",
				Environment: "test",
				ServerPort:  8080,
			},
			wantErr: "context",
		},
		{
			name:    "service name",
			ctx:     context.Background(),
			config:  Config{Environment: "test", ServerPort: 8080},
			wantErr: "service name",
		},
		{
			name:    "environment",
			ctx:     context.Background(),
			config:  Config{ServiceName: "gateway", ServerPort: 8080},
			wantErr: "environment",
		},
		{
			name: "server port",
			ctx:  context.Background(),
			config: Config{
				ServiceName: "gateway",
				Environment: "test",
			},
			wantErr: "server port",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := New(test.ctx, test.config)
			if err == nil || !strings.Contains(err.Error(), test.wantErr) {
				t.Fatalf("New() error = %v, want %q", err, test.wantErr)
			}
		})
	}
}
