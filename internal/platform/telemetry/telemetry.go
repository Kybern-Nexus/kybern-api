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
	otelprom "go.opentelemetry.io/otel/exporters/prometheus"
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
	serviceName    string
	serverName     string
	meterProvider  *metric.MeterProvider
	tracerProvider *sdktrace.TracerProvider
	propagator     propagation.TextMapPropagator
	metricsHandler http.Handler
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

	exporter, err := otelprom.New(otelprom.WithRegisterer(registry))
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
	}, nil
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
