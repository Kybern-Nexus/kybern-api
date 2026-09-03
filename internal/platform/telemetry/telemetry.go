package telemetry

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/attribute"
	otelprom "go.opentelemetry.io/otel/exporters/prometheus"
	otelmetric "go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.41.0"
)

type Config struct {
	ServiceName string
	Environment string
	ServerPort  int
}

type Runtime struct {
	serviceName                string
	serverName                 string
	meterProvider              *metric.MeterProvider
	tracerProvider             *sdktrace.TracerProvider
	propagator                 propagation.TextMapPropagator
	metricsHandler             http.Handler
	identitySecurityOperations otelmetric.Int64Counter
	billingWebhookOperations   otelmetric.Int64Counter
	workforceOperations        otelmetric.Int64Counter
}

func New(ctx context.Context, config Config) (*Runtime, error) {
	if ctx == nil {
		return nil, errors.New("telemetry context is required")
	}

	serviceName := strings.TrimSpace(config.ServiceName)
	if serviceName == "" {
		return nil, errors.New("telemetry service name is required")
	}
	environment := strings.TrimSpace(config.Environment)
	if environment == "" {
		return nil, errors.New("telemetry environment is required")
	}
	if config.ServerPort < 1 || config.ServerPort > 65535 {
		return nil, errors.New("telemetry server port must be between 1 and 65535")
	}

	res, err := resource.New(
		ctx,
		resource.WithSchemaURL(semconv.SchemaURL),
		resource.WithAttributes(
			semconv.ServiceName(serviceName),
			semconv.DeploymentEnvironmentNameKey.String(environment),
		),
	)
	if err != nil {
		return nil, fmt.Errorf("create telemetry resource: %w", err)
	}
	registry := prometheus.NewRegistry()
	for _, collector := range []prometheus.Collector{
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	} {
		if err := registry.Register(collector); err != nil {
			return nil, fmt.Errorf("register runtime metric collector: %w", err)
		}
	}

	exporter, err := otelprom.New(
		otelprom.WithRegisterer(registry),
		otelprom.WithoutScopeInfo(),
	)
	if err != nil {
		return nil, fmt.Errorf("create Prometheus metric exporter: %w", err)
	}

	meterProvider := metric.NewMeterProvider(
		metric.WithReader(exporter),
		metric.WithResource(res),
	)
	tracerProvider := sdktrace.NewTracerProvider(
		sdktrace.WithResource(res),
	)

	identitySecurityOperations, err := meterProvider.Meter(
		"github.com/Kybern-Nexus/kybern-api/internal/identity",
	).Int64Counter(
		"kybern.identity.security.operations",
		otelmetric.WithDescription("Identity security operations by bounded outcome and reason"),
	)
	if err != nil {
		return nil, fmt.Errorf("create identity security operation counter: %w", err)
	}
	billingWebhookOperations, err := meterProvider.Meter(
		"github.com/Kybern-Nexus/kybern-api/internal/billing",
	).Int64Counter(
		"kybern.billing.webhook.operations",
		otelmetric.WithDescription("Billing webhook operations by bounded outcome and reason"),
	)
	if err != nil {
		return nil, fmt.Errorf("create Billing webhook operation counter: %w", err)
	}
	workforceOperations, err := meterProvider.Meter(
		"github.com/Kybern-Nexus/kybern-api/internal/workforce",
	).Int64Counter(
		"kybern.workforce.operations",
		otelmetric.WithDescription("Workforce operations by bounded outcome and reason"),
	)
	if err != nil {
		return nil, fmt.Errorf("create Workforce operation counter: %w", err)
	}

	return &Runtime{
		serviceName: serviceName,
		serverName: net.JoinHostPort(
			serviceName,
			strconv.Itoa(config.ServerPort),
		),
		meterProvider:  meterProvider,
		tracerProvider: tracerProvider,
		propagator: propagation.NewCompositeTextMapPropagator(
			propagation.TraceContext{},
			propagation.Baggage{},
		),
		metricsHandler: promhttp.HandlerFor(
			registry,
			promhttp.HandlerOpts{EnableOpenMetrics: true},
		),
		identitySecurityOperations: identitySecurityOperations,
		billingWebhookOperations:   billingWebhookOperations,
		workforceOperations:        workforceOperations,
	}, nil
}

func (runtime *Runtime) RecordWorkforceOperation(
	ctx context.Context,
	operation string,
	outcome string,
	reason string,
) {
	if runtime == nil || runtime.workforceOperations == nil ||
		!validWorkforceOperation(operation) || !validWorkforceOutcome(outcome) ||
		!validWorkforceReason(reason) {
		return
	}
	runtime.workforceOperations.Add(ctx, 1, otelmetric.WithAttributes(
		attribute.String("workforce.operation", operation),
		attribute.String("workforce.outcome", outcome),
		attribute.String("workforce.reason", reason),
	))
}

func validWorkforceOperation(value string) bool {
	switch value {
	case "invite_staff", "accept_staff_invitation", "list_members", "read_member",
		"suspend_member", "reactivate_member", "offboard_member", "list_arm_memberships",
		"assign_arm", "end_arm", "list_application_access", "grant_application_access",
		"revoke_application_access", "deliver_staff_invitation", "invitation_delivery_ready":
		return true
	default:
		return false
	}
}

func validWorkforceOutcome(value string) bool {
	return value == "success" || value == "denied" || value == "conflict" || value == "unavailable"
}

func validWorkforceReason(value string) bool {
	switch value {
	case "completed", "replayed", "forbidden", "inactive_member", "state_conflict",
		"invalid_transition", "not_found", "validation", "invalid_invitation",
		"dependency_unavailable", "delivery_unavailable":
		return true
	default:
		return false
	}
}

func (runtime *Runtime) RecordBillingWebhook(ctx context.Context, outcome string, reason string) {
	if runtime == nil || runtime.billingWebhookOperations == nil ||
		!validBillingWebhookOutcome(outcome) || !validBillingWebhookReason(reason) {
		return
	}
	runtime.billingWebhookOperations.Add(ctx, 1, otelmetric.WithAttributes(
		attribute.String("billing.webhook.outcome", outcome),
		attribute.String("billing.webhook.reason", reason),
	))
}

func validBillingWebhookOutcome(value string) bool {
	return value == "accepted" || value == "rejected" || value == "retry"
}

func validBillingWebhookReason(value string) bool {
	switch value {
	case "processed", "replayed", "ignored", "payload_too_large", "invalid_signature",
		"invalid_payload", "transaction_not_found", "transaction_conflict", "repository_unavailable":
		return true
	default:
		return false
	}
}

func (runtime *Runtime) RecordIdentitySecurity(
	ctx context.Context,
	operation string,
	outcome string,
	reason string,
) {
	if runtime == nil || runtime.identitySecurityOperations == nil {
		return
	}
	if !validIdentitySecurityOperation(operation) ||
		!validIdentitySecurityOutcome(outcome) ||
		!validIdentitySecurityReason(reason) {
		return
	}
	runtime.identitySecurityOperations.Add(
		ctx,
		1,
		otelmetric.WithAttributes(
			attribute.String("identity.operation", operation),
			attribute.String("identity.outcome", outcome),
			attribute.String("identity.reason", reason),
		),
	)
}

func validIdentitySecurityOperation(value string) bool {
	switch value {
	case "login", "session_refresh", "session_logout", "session_replay",
		"first_login_password_change", "password_reset_request",
		"password_reset_confirm", "email_verification_request",
		"email_verification_confirm", "invitation_issue",
		"invitation_accept", "invitation_revoke", "session_verify", "csrf_verify":
		return true
	default:
		return false
	}
}

func validIdentitySecurityOutcome(value string) bool {
	return value == "success" || value == "failure" || value == "detected"
}

func validIdentitySecurityReason(value string) bool {
	switch value {
	case "authenticated", "invalid_credentials", "session_rotated",
		"session_revoked", "refresh_replay", "password_changed",
		"recovery_issued", "request_accepted", "email_verified", "invitation_issued",
		"invitation_accepted", "invitation_revoked", "invalid_session",
		"invalid_csrf", "csrf_missing", "origin_denied", "invalid_invitation",
		"invalid_password_reset", "invalid_email_verification", "forbidden",
		"conflict", "capacity", "validation", "unavailable", "unexpected":
		return true
	default:
		return false
	}
}

func (runtime *Runtime) WrapHTTPHandler(
	operation string,
	next http.Handler,
) http.Handler {
	if strings.TrimSpace(operation) == "" {
		operation = runtime.serviceName
	}
	return otelhttp.NewHandler(
		next,
		operation,
		otelhttp.WithTracerProvider(runtime.tracerProvider),
		otelhttp.WithMeterProvider(runtime.meterProvider),
		otelhttp.WithPropagators(runtime.propagator),
		otelhttp.WithServerName(runtime.serverName),
	)
}

func (runtime *Runtime) MetricsHandler() http.Handler {
	return runtime.metricsHandler
}

func (runtime *Runtime) Shutdown(ctx context.Context) error {
	if runtime == nil {
		return nil
	}
	return errors.Join(
		runtime.tracerProvider.Shutdown(ctx),
		runtime.meterProvider.Shutdown(ctx),
	)
}
