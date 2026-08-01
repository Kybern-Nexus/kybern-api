package main

import (
	"context"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/billing/paystack"
	gatewayauth "github.com/Kybern-Nexus/kybern-api/internal/gateway/auth"
	"github.com/Kybern-Nexus/kybern-api/internal/gateway/httpapi"
	"github.com/Kybern-Nexus/kybern-api/internal/gateway/ratelimit"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/config"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/logging"
	platformredis "github.com/Kybern-Nexus/kybern-api/internal/platform/redis"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/telemetry"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("invalid configuration", "error", err)
		os.Exit(1)
	}

	logger := logging.New(cfg.Environment)
	slog.SetDefault(logger)
	platformredis.UseLogger(logger)
	browserPolicy, err := httpapi.NewBrowserPolicy(httpapi.BrowserPolicyConfig{
		Environment:    cfg.Environment,
		SessionCookie:  cfg.SessionCookieName,
		SecureCookie:   cfg.SessionCookieSecure,
		SameSite:       cfg.SessionCookieSameSite,
		TrustedOrigins: cfg.TrustedFrontendOrigins,
	})
	if err != nil {
		logger.Error("browser security policy configuration failed", "error", err)
		os.Exit(1)
	}

	startupCtx, startupCancel := context.WithTimeout(
		context.Background(),
		10*time.Second,
	)
	defer startupCancel()
	telemetryRuntime, err := telemetry.New(startupCtx, telemetry.Config{
		ServiceName: cfg.TelemetryService,
		Environment: cfg.Environment,
		ServerPort:  cfg.HTTPPort,
	})
	if err != nil {
		logger.Error("telemetry startup failed", "error", err)
		os.Exit(1)
	}

	db, err := database.Open(startupCtx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("database startup failed", "error", err)
		os.Exit(1)
	}
	defer db.Close()
	authentication, err := identity.NewPostgreSQLAuthenticationService(
		db,
		identity.DefaultAuthenticationConfig(),
	)
	if err != nil {
		logger.Error("Identity authentication startup failed", "error", err)
		os.Exit(1)
	}
	invitations, err := identity.NewPostgreSQLInvitationService(
		db,
		identity.DefaultInvitationConfig(),
	)
	if err != nil {
		logger.Error("Identity invitation startup failed", "error", err)
		os.Exit(1)
	}
	recovery, err := identity.NewPostgreSQLRecoveryService(
		db,
		identity.DefaultRecoveryConfig(),
	)
	if err != nil {
		logger.Error("Identity recovery startup failed", "error", err)
		os.Exit(1)
	}
	sessionMiddleware, err := httpapi.NewSessionMiddleware(
		logger,
		browserPolicy,
		gatewayauth.NewIdentitySessionVerifier(authentication),
	)
	if err != nil {
		logger.Error("Identity session middleware startup failed", "error", err)
		os.Exit(1)
	}
	identityAPI, err := httpapi.NewIdentityAPI(
		logger,
		browserPolicy,
		sessionMiddleware,
		authentication,
		invitations,
		recovery,
		nil,
		telemetryRuntime,
	)
	if err != nil {
		logger.Error("Identity HTTP API startup failed", "error", err)
		os.Exit(1)
	}
	logger.Warn(
		"Identity one-time-secret delivery disabled",
		"reason", "a notification adapter is not configured",
	)

	ctx, stop := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer stop()

	dependencies := []httpapi.DependencyCheck{
		{
			Name:     "postgresql",
			Required: true,
			Checker:  db,
		},
	}
	serverOptions := []httpapi.Option{
		httpapi.WithTelemetry(telemetryRuntime),
		httpapi.WithBrowserPolicy(browserPolicy),
		httpapi.WithIdentityAPI(identityAPI),
	}
	paystackSecret, _, err := paystack.LoadConfigFromEnvironment()
	if err != nil {
		logger.Error("Paystack configuration failed", "error", err)
		os.Exit(1)
	}
	if paystackSecret != "" {
		verifier, err := paystack.NewWebhookVerifier(paystackSecret)
		if err != nil {
			logger.Error("Paystack webhook verifier startup failed", "error", err)
			os.Exit(1)
		}
		processor, err := billing.NewPostgreSQLPaystackWebhookService(db)
		if err != nil {
			logger.Error("Billing webhook service startup failed", "error", err)
			os.Exit(1)
		}
		billingAPI, err := httpapi.NewBillingAPI(logger, verifier, processor, telemetryRuntime)
		if err != nil {
			logger.Error("Billing webhook API startup failed", "error", err)
			os.Exit(1)
		}
		serverOptions = append(serverOptions, httpapi.WithBillingAPI(billingAPI))
	} else if strings.EqualFold(cfg.Environment, "production") {
		logger.Error("Paystack webhook configuration failed", "error", "PAYSTACK_SECRET_KEY is required in production")
		os.Exit(1)
	} else {
		logger.Warn("Paystack webhook disabled", "reason", "PAYSTACK_SECRET_KEY is not configured")
	}
	if cfg.RedisURL != "" {
		redisClient, err := platformredis.Open(cfg.RedisURL)
		if err != nil {
			logger.Error("Redis configuration failed", "error", err)
			os.Exit(1)
		}
		defer func() {
			if err := redisClient.Close(); err != nil {
				logger.Warn("Redis shutdown failed", "error", err)
			}
		}()
		dependencies = append(dependencies, httpapi.DependencyCheck{
			Name:    "redis",
			Checker: redisClient,
		})
		serverOptions = append(
			serverOptions,
			httpapi.WithRateLimiter(
				ratelimit.NewRedisLimiter(redisClient),
				ratelimit.Policy{
					Name:        "public",
					Limit:       cfg.RateLimitRequests,
					Window:      cfg.RateLimitWindow,
					FailureMode: ratelimit.FailOpen,
				},
			),
		)
	} else {
		logger.Warn(
			"Redis and distributed rate limiting disabled",
			"reason", "REDIS_URL is not configured",
		)
	}

	serverOptions = append(
		serverOptions,
		httpapi.WithDependencies(dependencies...),
	)
	server := httpapi.NewServer(cfg.HTTPPort, logger, serverOptions...)

	go func() {
		if err := server.ListenAndServe(); err != nil {
			logger.Error("HTTP server stopped unexpectedly", "error", err)
			stop()
		}
	}()

	logger.Info(
		"API started",
		"environment", cfg.Environment,
		"port", cfg.HTTPPort,
	)

	<-ctx.Done()

	shutdownCtx, cancel := context.WithTimeout(
		context.Background(),
		cfg.ShutdownTimeout,
	)
	defer cancel()

	if err := server.Shutdown(shutdownCtx); err != nil {
		logger.Error("API shutdown failed", "error", err)
		os.Exit(1)
	}
	if err := telemetryRuntime.Shutdown(shutdownCtx); err != nil {
		logger.Error("telemetry shutdown failed", "error", err)
		os.Exit(1)
	}

	logger.Info("API stopped")
}
