package config

import (
	"testing"
	"time"
)

func TestLoadDefaults(t *testing.T) {
	t.Setenv("APP_ENV", "")
	t.Setenv("HTTP_PORT", "")
	t.Setenv("SHUTDOWN_TIMEOUT", "")
	t.Setenv("REDIS_URL", "")
	t.Setenv("OTEL_SERVICE_NAME", "")
	t.Setenv("RATE_LIMIT_REQUESTS", "")
	t.Setenv("RATE_LIMIT_WINDOW", "")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if cfg.Environment != defaultEnvironment {
		t.Errorf("Environment = %q, want %q", cfg.Environment, defaultEnvironment)
	}
	if cfg.HTTPPort != defaultHTTPPort {
		t.Errorf("HTTPPort = %d, want %d", cfg.HTTPPort, defaultHTTPPort)
	}
	if cfg.ShutdownTimeout != defaultShutdownTimeout {
		t.Errorf(
			"ShutdownTimeout = %s, want %s",
			cfg.ShutdownTimeout,
			defaultShutdownTimeout,
		)
	}
	if cfg.TelemetryService != defaultTelemetryService {
		t.Errorf(
			"TelemetryService = %q, want %q",
			cfg.TelemetryService,
			defaultTelemetryService,
		)
	}
	if cfg.RateLimitRequests != defaultRateLimitRequests {
		t.Errorf(
			"RateLimitRequests = %d, want %d",
			cfg.RateLimitRequests,
			defaultRateLimitRequests,
		)
	}
	if cfg.RateLimitWindow != defaultRateLimitWindow {
		t.Errorf(
			"RateLimitWindow = %s, want %s",
			cfg.RateLimitWindow,
			defaultRateLimitWindow,
		)
	}
}

func TestLoadOverrides(t *testing.T) {
	t.Setenv("APP_ENV", "test")
	t.Setenv("HTTP_PORT", "9090")
	t.Setenv("SHUTDOWN_TIMEOUT", "3s")
	t.Setenv("REDIS_URL", "redis://localhost:6379/1")
	t.Setenv("OTEL_SERVICE_NAME", "kybern-test-gateway")
	t.Setenv("RATE_LIMIT_REQUESTS", "25")
	t.Setenv("RATE_LIMIT_WINDOW", "15s")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}

	if cfg.Environment != "test" {
		t.Errorf("Environment = %q, want test", cfg.Environment)
	}
	if cfg.HTTPPort != 9090 {
		t.Errorf("HTTPPort = %d, want 9090", cfg.HTTPPort)
	}
	if cfg.ShutdownTimeout != 3*time.Second {
		t.Errorf("ShutdownTimeout = %s, want 3s", cfg.ShutdownTimeout)
	}
	if cfg.RedisURL != "redis://localhost:6379/1" {
		t.Errorf("RedisURL = %q", cfg.RedisURL)
	}
	if cfg.TelemetryService != "kybern-test-gateway" {
		t.Errorf("TelemetryService = %q", cfg.TelemetryService)
	}
	if cfg.RateLimitRequests != 25 {
		t.Errorf("RateLimitRequests = %d, want 25", cfg.RateLimitRequests)
	}
	if cfg.RateLimitWindow != 15*time.Second {
		t.Errorf("RateLimitWindow = %s, want 15s", cfg.RateLimitWindow)
	}
}

func TestLoadRejectsInvalidValues(t *testing.T) {
	tests := []struct {
		name  string
		key   string
		value string
	}{
		{name: "non-numeric port", key: "HTTP_PORT", value: "api"},
		{name: "out-of-range port", key: "HTTP_PORT", value: "70000"},
		{name: "invalid duration", key: "SHUTDOWN_TIMEOUT", value: "soon"},
		{name: "negative duration", key: "SHUTDOWN_TIMEOUT", value: "-1s"},
		{name: "non-numeric rate limit", key: "RATE_LIMIT_REQUESTS", value: "many"},
		{name: "zero rate limit", key: "RATE_LIMIT_REQUESTS", value: "0"},
		{name: "invalid rate window", key: "RATE_LIMIT_WINDOW", value: "later"},
		{name: "negative rate window", key: "RATE_LIMIT_WINDOW", value: "-1s"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("HTTP_PORT", "")
			t.Setenv("SHUTDOWN_TIMEOUT", "")
			t.Setenv("RATE_LIMIT_REQUESTS", "")
			t.Setenv("RATE_LIMIT_WINDOW", "")
			t.Setenv(tt.key, tt.value)

			if _, err := Load(); err == nil {
				t.Fatal("Load() error = nil, want an error")
			}
		})
	}
}
