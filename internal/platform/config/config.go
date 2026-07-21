package config

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

const (
	defaultEnvironment       = "development"
	defaultHTTPPort          = 8080
	defaultShutdownTimeout   = 10 * time.Second
	defaultTelemetryService  = "kybern-api-gateway"
	defaultRateLimitRequests = 120
	defaultRateLimitWindow   = time.Minute
)

type Config struct {
	Environment       string
	HTTPPort          int
	ShutdownTimeout   time.Duration
	DatabaseURL       string
	RedisURL          string
	TelemetryService  string
	RateLimitRequests int
	RateLimitWindow   time.Duration
}

func Load() (Config, error) {
	httpPort, err := intFromEnv("HTTP_PORT", defaultHTTPPort)
	if err != nil {
		return Config{}, err
	}

	shutdownTimeout, err := durationFromEnv(
		"SHUTDOWN_TIMEOUT",
		defaultShutdownTimeout,
	)
	if err != nil {
		return Config{}, err
	}

	rateLimitRequests, err := positiveIntFromEnv(
		"RATE_LIMIT_REQUESTS",
		defaultRateLimitRequests,
	)
	if err != nil {
		return Config{}, err
	}

	rateLimitWindow, err := durationFromEnv(
		"RATE_LIMIT_WINDOW",
		defaultRateLimitWindow,
	)
	if err != nil {
		return Config{}, err
	}

	return Config{
		Environment:       stringFromEnv("APP_ENV", defaultEnvironment),
		HTTPPort:          httpPort,
		ShutdownTimeout:   shutdownTimeout,
		DatabaseURL:       os.Getenv("DATABASE_URL"),
		RedisURL:          os.Getenv("REDIS_URL"),
		TelemetryService:  stringFromEnv("OTEL_SERVICE_NAME", defaultTelemetryService),
		RateLimitRequests: rateLimitRequests,
		RateLimitWindow:   rateLimitWindow,
	}, nil
}

func stringFromEnv(name string, fallback string) string {
	value := os.Getenv(name)
	if value == "" {
		return fallback
	}
	return value
}

func intFromEnv(name string, fallback int) (int, error) {
	value := os.Getenv(name)
	if value == "" {
		return fallback, nil
	}

	parsed, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer: %w", name, err)
	}
	if parsed < 1 || parsed > 65535 {
		return 0, fmt.Errorf("%s must be between 1 and 65535", name)
	}
	return parsed, nil
}

func positiveIntFromEnv(name string, fallback int) (int, error) {
	value := os.Getenv(name)
	if value == "" {
		return fallback, nil
	}

	parsed, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer: %w", name, err)
	}
	if parsed < 1 {
		return 0, fmt.Errorf("%s must be greater than zero", name)
	}
	return parsed, nil
}

func durationFromEnv(name string, fallback time.Duration) (time.Duration, error) {
	value := os.Getenv(name)
	if value == "" {
		return fallback, nil
	}

	parsed, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("%s must be a duration: %w", name, err)
	}
	if parsed <= 0 {
		return 0, fmt.Errorf("%s must be greater than zero", name)
	}
	return parsed, nil
}
