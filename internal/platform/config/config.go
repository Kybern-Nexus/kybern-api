package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	defaultEnvironment           = "development"
	defaultHTTPPort              = 8080
	defaultShutdownTimeout       = 10 * time.Second
	defaultTelemetryService      = "kybern-api-gateway"
	defaultRateLimitRequests     = 120
	defaultRateLimitWindow       = time.Minute
	defaultPublicCacheTTL        = 5 * time.Minute
	defaultPublicCacheMaxAge     = time.Minute
	defaultLocalCookieName       = "kybern_local_session"
	defaultProdCookieName        = "__Host-kybern_session"
	defaultCookieSameSite        = "Lax"
	defaultLocalOrigin           = "http://localhost:3000"
	defaultDraftInactiveAfter    = 30 * 24 * time.Hour
	defaultDraftPurgeAfter       = 30 * 24 * time.Hour
	defaultDraftCleanupInterval  = time.Hour
	defaultDraftCleanupBatchSize = 100
)

type Config struct {
	AcademyQAFixturesEnabled         bool
	Environment                      string
	HTTPPort                         int
	ShutdownTimeout                  time.Duration
	DatabaseURL                      string
	RedisURL                         string
	TelemetryService                 string
	RateLimitRequests                int
	RateLimitWindow                  time.Duration
	PublicCacheTTL                   time.Duration
	PublicCacheClientMaxAge          time.Duration
	SessionCookieName                string
	SessionCookieSecure              bool
	SessionCookieSameSite            string
	TrustedFrontendOrigins           []string
	ApplicationDraftInactiveAfter    time.Duration
	ApplicationDraftPurgeAfter       time.Duration
	ApplicationDraftCleanupInterval  time.Duration
	ApplicationDraftCleanupBatchSize int
}

func Load() (Config, error) {
	environment := stringFromEnv("APP_ENV", defaultEnvironment)
	qaFixtures, err := boolFromEnv("ACADEMY_QA_FIXTURES_ENABLED", false)
	if err != nil {
		return Config{}, err
	}
	if qaFixtures && environment != "development" {
		return Config{}, fmt.Errorf("ACADEMY_QA_FIXTURES_ENABLED is restricted to development")
	}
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
	publicCacheTTL, err := durationFromEnv("PUBLIC_CACHE_TTL", defaultPublicCacheTTL)
	if err != nil {
		return Config{}, err
	}
	publicCacheClientMaxAge, err := durationFromEnv("PUBLIC_CACHE_CLIENT_MAX_AGE", defaultPublicCacheMaxAge)
	if err != nil {
		return Config{}, err
	}
	if publicCacheClientMaxAge > publicCacheTTL {
		return Config{}, fmt.Errorf("PUBLIC_CACHE_CLIENT_MAX_AGE must not exceed PUBLIC_CACHE_TTL")
	}
	if publicCacheTTL < time.Second || publicCacheClientMaxAge < time.Second {
		return Config{}, fmt.Errorf("PUBLIC_CACHE_TTL and PUBLIC_CACHE_CLIENT_MAX_AGE must be at least one second")
	}

	defaultCookieName := defaultLocalCookieName
	defaultCookieSecure := false
	defaultOrigins := defaultLocalOrigin
	if strings.EqualFold(environment, "production") {
		defaultCookieName = defaultProdCookieName
		defaultCookieSecure = true
		defaultOrigins = ""
	}
	sessionCookieSecure, err := boolFromEnv(
		"SESSION_COOKIE_SECURE",
		defaultCookieSecure,
	)
	if err != nil {
		return Config{}, err
	}
	sessionCookieName := stringFromEnv("SESSION_COOKIE_NAME", defaultCookieName)
	sessionCookieSameSite := stringFromEnv(
		"SESSION_COOKIE_SAME_SITE",
		defaultCookieSameSite,
	)
	trustedFrontendOrigins, err := listFromEnv(
		"TRUSTED_FRONTEND_ORIGINS",
		defaultOrigins,
	)
	if err != nil {
		return Config{}, err
	}
	draftInactiveAfter, err := durationFromEnv("APPLICATION_DRAFT_INACTIVE_AFTER", defaultDraftInactiveAfter)
	if err != nil {
		return Config{}, err
	}
	draftPurgeAfter, err := durationFromEnv("APPLICATION_DRAFT_PURGE_AFTER", defaultDraftPurgeAfter)
	if err != nil {
		return Config{}, err
	}
	draftCleanupInterval, err := durationFromEnv("APPLICATION_DRAFT_CLEANUP_INTERVAL", defaultDraftCleanupInterval)
	if err != nil {
		return Config{}, err
	}
	draftCleanupBatchSize, err := positiveIntFromEnv("APPLICATION_DRAFT_CLEANUP_BATCH_SIZE", defaultDraftCleanupBatchSize)
	if err != nil {
		return Config{}, err
	}
	if draftCleanupBatchSize > 100 {
		return Config{}, fmt.Errorf("APPLICATION_DRAFT_CLEANUP_BATCH_SIZE must not exceed 100")
	}
	if err := validateBrowserEnvironment(
		environment,
		sessionCookieName,
		sessionCookieSecure,
		sessionCookieSameSite,
		trustedFrontendOrigins,
	); err != nil {
		return Config{}, err
	}

	return Config{
		AcademyQAFixturesEnabled:         qaFixtures,
		Environment:                      environment,
		HTTPPort:                         httpPort,
		ShutdownTimeout:                  shutdownTimeout,
		DatabaseURL:                      os.Getenv("DATABASE_URL"),
		RedisURL:                         os.Getenv("REDIS_URL"),
		TelemetryService:                 stringFromEnv("OTEL_SERVICE_NAME", defaultTelemetryService),
		RateLimitRequests:                rateLimitRequests,
		RateLimitWindow:                  rateLimitWindow,
		PublicCacheTTL:                   publicCacheTTL,
		PublicCacheClientMaxAge:          publicCacheClientMaxAge,
		SessionCookieName:                sessionCookieName,
		SessionCookieSecure:              sessionCookieSecure,
		SessionCookieSameSite:            sessionCookieSameSite,
		TrustedFrontendOrigins:           trustedFrontendOrigins,
		ApplicationDraftInactiveAfter:    draftInactiveAfter,
		ApplicationDraftPurgeAfter:       draftPurgeAfter,
		ApplicationDraftCleanupInterval:  draftCleanupInterval,
		ApplicationDraftCleanupBatchSize: draftCleanupBatchSize,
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

func boolFromEnv(name string, fallback bool) (bool, error) {
	value := os.Getenv(name)
	if value == "" {
		return fallback, nil
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return false, fmt.Errorf("%s must be a boolean: %w", name, err)
	}
	return parsed, nil
}

func listFromEnv(name string, fallback string) ([]string, error) {
	value := os.Getenv(name)
	if value == "" {
		value = fallback
	}
	if value == "" {
		return nil, nil
	}
	items := strings.Split(value, ",")
	result := make([]string, 0, len(items))
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" {
			return nil, fmt.Errorf("%s must not contain an empty entry", name)
		}
		result = append(result, item)
	}
	return result, nil
}

func validateBrowserEnvironment(
	environment string,
	cookieName string,
	cookieSecure bool,
	sameSite string,
	trustedOrigins []string,
) error {
	switch strings.ToLower(strings.TrimSpace(sameSite)) {
	case "lax", "strict":
	default:
		return fmt.Errorf(
			"SESSION_COOKIE_SAME_SITE must be Lax or Strict; None requires an architecture review",
		)
	}
	if !strings.EqualFold(environment, "production") {
		if !cookieSecure && strings.HasPrefix(cookieName, "__Host-") {
			return fmt.Errorf(
				"SESSION_COOKIE_NAME must use a distinct local name when SESSION_COOKIE_SECURE is false",
			)
		}
		return nil
	}
	if !cookieSecure {
		return fmt.Errorf("SESSION_COOKIE_SECURE must be true in production")
	}
	if !strings.HasPrefix(cookieName, "__Host-") {
		return fmt.Errorf("SESSION_COOKIE_NAME must use the __Host- prefix in production")
	}
	if len(trustedOrigins) == 0 {
		return fmt.Errorf("TRUSTED_FRONTEND_ORIGINS is required in production")
	}
	return nil
}
