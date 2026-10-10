package config

import (
	"testing"
	"time"
)

func TestLoadDefaults(t *testing.T) {
	t.Setenv("ACADEMY_QA_FIXTURES_ENABLED", "")
	t.Setenv("APP_ENV", "")
	t.Setenv("HTTP_PORT", "")
	t.Setenv("SHUTDOWN_TIMEOUT", "")
	t.Setenv("REDIS_URL", "")
	t.Setenv("OTEL_SERVICE_NAME", "")
	t.Setenv("RATE_LIMIT_REQUESTS", "")
	t.Setenv("RATE_LIMIT_WINDOW", "")
	t.Setenv("PUBLIC_CACHE_TTL", "")
	t.Setenv("PUBLIC_CACHE_CLIENT_MAX_AGE", "")
	t.Setenv("SESSION_COOKIE_NAME", "")
	t.Setenv("SESSION_COOKIE_SECURE", "")
	t.Setenv("SESSION_COOKIE_SAME_SITE", "")
	t.Setenv("TRUSTED_FRONTEND_ORIGINS", "")
	t.Setenv("APPLICATION_DRAFT_INACTIVE_AFTER", "")
	t.Setenv("APPLICATION_DRAFT_PURGE_AFTER", "")
	t.Setenv("APPLICATION_DRAFT_CLEANUP_INTERVAL", "")
	t.Setenv("APPLICATION_DRAFT_CLEANUP_BATCH_SIZE", "")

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
	if cfg.PublicCacheTTL != defaultPublicCacheTTL || cfg.PublicCacheClientMaxAge != defaultPublicCacheMaxAge {
		t.Errorf("public cache defaults = %s/%s", cfg.PublicCacheTTL, cfg.PublicCacheClientMaxAge)
	}
	if cfg.SessionCookieName != defaultLocalCookieName || cfg.SessionCookieSecure {
		t.Errorf(
			"local session cookie = %q secure=%t",
			cfg.SessionCookieName,
			cfg.SessionCookieSecure,
		)
	}
	if cfg.SessionCookieSameSite != defaultCookieSameSite {
		t.Errorf("SessionCookieSameSite = %q", cfg.SessionCookieSameSite)
	}
	if len(cfg.TrustedFrontendOrigins) != 1 ||
		cfg.TrustedFrontendOrigins[0] != defaultLocalOrigin {
		t.Errorf("TrustedFrontendOrigins = %v", cfg.TrustedFrontendOrigins)
	}
	if cfg.ApplicationDraftInactiveAfter != defaultDraftInactiveAfter ||
		cfg.ApplicationDraftPurgeAfter != defaultDraftPurgeAfter ||
		cfg.ApplicationDraftCleanupInterval != defaultDraftCleanupInterval ||
		cfg.ApplicationDraftCleanupBatchSize != defaultDraftCleanupBatchSize {
		t.Errorf("draft retention defaults = %s/%s/%s/%d", cfg.ApplicationDraftInactiveAfter, cfg.ApplicationDraftPurgeAfter, cfg.ApplicationDraftCleanupInterval, cfg.ApplicationDraftCleanupBatchSize)
	}
}

func TestQAFixturesRequireExplicitDevelopmentFlag(t *testing.T) {
	t.Setenv("APP_ENV", "development")
	t.Setenv("ACADEMY_QA_FIXTURES_ENABLED", "")
	cfg, err := Load()
	if err != nil || cfg.AcademyQAFixturesEnabled {
		t.Fatalf("default=%+v err=%v", cfg, err)
	}
	t.Setenv("ACADEMY_QA_FIXTURES_ENABLED", "true")
	cfg, err = Load()
	if err != nil || !cfg.AcademyQAFixturesEnabled {
		t.Fatalf("enabled=%+v err=%v", cfg, err)
	}
	for _, environment := range []string{"production", "staging", "test"} {
		t.Setenv("APP_ENV", environment)
		if _, err = Load(); err == nil {
			t.Fatalf("fixtures enabled in %s", environment)
		}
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
	t.Setenv("PUBLIC_CACHE_TTL", "10m")
	t.Setenv("PUBLIC_CACHE_CLIENT_MAX_AGE", "45s")
	t.Setenv("SESSION_COOKIE_NAME", "kybern_test_session")
	t.Setenv("SESSION_COOKIE_SECURE", "true")
	t.Setenv("SESSION_COOKIE_SAME_SITE", "Strict")
	t.Setenv(
		"TRUSTED_FRONTEND_ORIGINS",
		"https://admin.example.com, https://student.example.com",
	)
	t.Setenv("APPLICATION_DRAFT_INACTIVE_AFTER", "48h")
	t.Setenv("APPLICATION_DRAFT_PURGE_AFTER", "72h")
	t.Setenv("APPLICATION_DRAFT_CLEANUP_INTERVAL", "5m")
	t.Setenv("APPLICATION_DRAFT_CLEANUP_BATCH_SIZE", "25")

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
	if cfg.PublicCacheTTL != 10*time.Minute || cfg.PublicCacheClientMaxAge != 45*time.Second {
		t.Errorf("public cache overrides = %s/%s", cfg.PublicCacheTTL, cfg.PublicCacheClientMaxAge)
	}
	if cfg.SessionCookieName != "kybern_test_session" || !cfg.SessionCookieSecure ||
		cfg.SessionCookieSameSite != "Strict" {
		t.Errorf(
			"session cookie configuration = %q secure=%t same_site=%q",
			cfg.SessionCookieName,
			cfg.SessionCookieSecure,
			cfg.SessionCookieSameSite,
		)
	}
	if len(cfg.TrustedFrontendOrigins) != 2 ||
		cfg.TrustedFrontendOrigins[1] != "https://student.example.com" {
		t.Errorf("TrustedFrontendOrigins = %v", cfg.TrustedFrontendOrigins)
	}
	if cfg.ApplicationDraftInactiveAfter != 48*time.Hour || cfg.ApplicationDraftPurgeAfter != 72*time.Hour ||
		cfg.ApplicationDraftCleanupInterval != 5*time.Minute || cfg.ApplicationDraftCleanupBatchSize != 25 {
		t.Errorf("draft retention overrides = %s/%s/%s/%d", cfg.ApplicationDraftInactiveAfter, cfg.ApplicationDraftPurgeAfter, cfg.ApplicationDraftCleanupInterval, cfg.ApplicationDraftCleanupBatchSize)
	}
}

func TestLoadUsesLockedProductionBrowserDefaults(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	t.Setenv("SESSION_COOKIE_NAME", "")
	t.Setenv("SESSION_COOKIE_SECURE", "")
	t.Setenv("SESSION_COOKIE_SAME_SITE", "")
	t.Setenv("TRUSTED_FRONTEND_ORIGINS", "https://admin.example.com")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.SessionCookieName != defaultProdCookieName ||
		!cfg.SessionCookieSecure ||
		cfg.SessionCookieSameSite != defaultCookieSameSite {
		t.Errorf(
			"production cookie = %q secure=%t same_site=%q",
			cfg.SessionCookieName,
			cfg.SessionCookieSecure,
			cfg.SessionCookieSameSite,
		)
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
		{name: "invalid public cache TTL", key: "PUBLIC_CACHE_TTL", value: "later"},
		{name: "zero public client max age", key: "PUBLIC_CACHE_CLIENT_MAX_AGE", value: "0s"},
		{name: "invalid cookie secure", key: "SESSION_COOKIE_SECURE", value: "sometimes"},
		{name: "SameSite None", key: "SESSION_COOKIE_SAME_SITE", value: "None"},
		{name: "empty trusted origin entry", key: "TRUSTED_FRONTEND_ORIGINS", value: "http://localhost:3000,"},
		{name: "invalid draft inactivity", key: "APPLICATION_DRAFT_INACTIVE_AFTER", value: "later"},
		{name: "zero draft purge", key: "APPLICATION_DRAFT_PURGE_AFTER", value: "0s"},
		{name: "invalid draft cleanup interval", key: "APPLICATION_DRAFT_CLEANUP_INTERVAL", value: "daily"},
		{name: "oversized draft cleanup batch", key: "APPLICATION_DRAFT_CLEANUP_BATCH_SIZE", value: "101"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("HTTP_PORT", "")
			t.Setenv("SHUTDOWN_TIMEOUT", "")
			t.Setenv("RATE_LIMIT_REQUESTS", "")
			t.Setenv("RATE_LIMIT_WINDOW", "")
			t.Setenv("PUBLIC_CACHE_TTL", "")
			t.Setenv("PUBLIC_CACHE_CLIENT_MAX_AGE", "")
			t.Setenv("SESSION_COOKIE_NAME", "")
			t.Setenv("SESSION_COOKIE_SECURE", "")
			t.Setenv("SESSION_COOKIE_SAME_SITE", "")
			t.Setenv("TRUSTED_FRONTEND_ORIGINS", "")
			t.Setenv("APPLICATION_DRAFT_INACTIVE_AFTER", "")
			t.Setenv("APPLICATION_DRAFT_PURGE_AFTER", "")
			t.Setenv("APPLICATION_DRAFT_CLEANUP_INTERVAL", "")
			t.Setenv("APPLICATION_DRAFT_CLEANUP_BATCH_SIZE", "")
			t.Setenv(tt.key, tt.value)

			if _, err := Load(); err == nil {
				t.Fatal("Load() error = nil, want an error")
			}
		})
	}
}

func TestLoadRejectsPublicCacheClientAgeAboveStorageTTL(t *testing.T) {
	t.Setenv("PUBLIC_CACHE_TTL", "30s")
	t.Setenv("PUBLIC_CACHE_CLIENT_MAX_AGE", "31s")
	if _, err := Load(); err == nil {
		t.Fatal("Load() error = nil, want public cache policy rejection")
	}
}

func TestLoadRejectsRelaxedProductionBrowserPolicy(t *testing.T) {
	tests := []struct {
		name       string
		cookieName string
		secure     string
		origins    string
	}{
		{
			name:       "insecure cookie",
			cookieName: defaultProdCookieName,
			secure:     "false",
			origins:    "https://admin.example.com",
		},
		{
			name:       "cookie without Host prefix",
			cookieName: defaultLocalCookieName,
			secure:     "true",
			origins:    "https://admin.example.com",
		},
		{
			name:       "missing trusted origins",
			cookieName: defaultProdCookieName,
			secure:     "true",
			origins:    "",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("APP_ENV", "production")
			t.Setenv("SESSION_COOKIE_NAME", test.cookieName)
			t.Setenv("SESSION_COOKIE_SECURE", test.secure)
			t.Setenv("SESSION_COOKIE_SAME_SITE", "Lax")
			t.Setenv("TRUSTED_FRONTEND_ORIGINS", test.origins)
			if _, err := Load(); err == nil {
				t.Fatal("Load() error = nil, want production policy rejection")
			}
		})
	}
}
