package main

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/admin"
	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/billing/paystack"
	"github.com/Kybern-Nexus/kybern-api/internal/consulting"
	"github.com/Kybern-Nexus/kybern-api/internal/content"
	gatewayauth "github.com/Kybern-Nexus/kybern-api/internal/gateway/auth"
	"github.com/Kybern-Nexus/kybern-api/internal/gateway/httpapi"
	"github.com/Kybern-Nexus/kybern-api/internal/gateway/publiccache"
	"github.com/Kybern-Nexus/kybern-api/internal/gateway/ratelimit"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/adminnotification"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/enrollmentbilling"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/enrollmentcheckout"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/identitynotification"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/instructoradmin"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/workforceaccess"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/workspaceaccess"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/config"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/logging"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/media"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/notification/resend"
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
		Environment:       cfg.Environment,
		SessionCookie:     cfg.SessionCookieName,
		SecureCookie:      cfg.SessionCookieSecure,
		SameSite:          cfg.SessionCookieSameSite,
		TrustedOrigins:    cfg.TrustedFrontendOrigins,
		AppOrigins:        browserSessionAppOrigins(cfg.Environment),
		RequireAppSession: true,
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
	invitations, err := workforceaccess.NewPostgreSQLPrivilegedInvitations(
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
	var identityDelivery httpapi.IdentityDelivery
	var applicantAccessDelivery httpapi.ApplicantAccessDelivery
	emailConfig, emailEnabled, err := resend.Load(os.Getenv)
	if err != nil {
		logger.Error("invalid Identity email configuration")
		os.Exit(1)
	}
	if emailEnabled {
		sender, err := resend.New(emailConfig, nil)
		if err != nil {
			logger.Error("Identity email sender initialization failed")
			os.Exit(1)
		}
		delivery, err := identitynotification.New(sender)
		if err != nil {
			logger.Error("Identity email delivery initialization failed")
			os.Exit(1)
		}
		identityDelivery = delivery
		applicantAccessDelivery = delivery
	}
	identityAPI, err := httpapi.NewIdentityAPI(
		logger,
		browserPolicy,
		sessionMiddleware,
		authentication,
		invitations,
		recovery,
		identityDelivery,
		telemetryRuntime,
	)
	if err != nil {
		logger.Error("Identity HTTP API startup failed", "error", err)
		os.Exit(1)
	}
	identityAPI.ConfigureWorkspaceAccess(workspaceaccess.New(db))
	profileService, err := identity.NewAccountProfileService(db)
	if err != nil {
		logger.Error("Account profile startup failed", "error", err)
		os.Exit(1)
	}
	if err = identityAPI.ConfigureAccountProfiles(profileService); err != nil {
		logger.Error("Account profile API startup failed", "error", err)
		os.Exit(1)
	}
	if !emailEnabled {
		logger.Warn("Identity one-time-secret delivery disabled", "reason", "explicit email configuration is not enabled")
	}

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
	paystackSecret, paystackConfig, err := paystack.LoadConfigFromEnvironment()
	if err != nil {
		logger.Error("Paystack configuration failed", "error", err)
		os.Exit(1)
	}
	var checkoutAPI *enrollmentcheckout.Service
	var paymentRecovery *billing.PaymentRecoveryService
	if paystackSecret != "" {
		provider, providerErr := paystack.NewClient(paystackSecret, paystackConfig, nil)
		if providerErr != nil {
			logger.Error("Paystack client startup failed", "error", providerErr)
			os.Exit(1)
		}
		paymentRecovery, err = billing.NewPaymentRecoveryService(db, provider)
		if err != nil {
			logger.Error("Payment recovery startup failed", "error", err)
			os.Exit(1)
		}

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
		checkoutAPI, err = enrollmentcheckout.NewPostgreSQLService(db, provider)
		if err != nil {
			logger.Error("Enrollment checkout startup failed", "error", err)
			os.Exit(1)
		}
	} else if strings.EqualFold(cfg.Environment, "production") {
		logger.Error("Paystack webhook configuration failed", "error", "PAYSTACK_SECRET_KEY is required in production")
		os.Exit(1)
	} else {
		logger.Warn("Paystack webhook disabled", "reason", "PAYSTACK_SECRET_KEY is not configured")
	}
	authorization, err := identity.NewPostgreSQLAuthorizationService(db)
	if err != nil {
		logger.Error("Academy authorization startup failed", "error", err)
		os.Exit(1)
	}
	adminInbox, err := admin.NewService(db, adminnotification.Authorizer{Identity: authorization})
	if err != nil {
		logger.Error("Admin notifications startup failed", "error", err)
		os.Exit(1)
	}
	adminInboxAPI, err := httpapi.NewAdminNotificationsAPI(logger, sessionMiddleware, adminInbox)
	if err != nil {
		logger.Error("Admin notification API startup failed", "error", err)
		os.Exit(1)
	}
	serverOptions = append(serverOptions, httpapi.WithAdminNotificationsAPI(adminInboxAPI))
	contentService, err := content.NewPostgreSQLService(db, gatewayContentAuthorizer{authorization: authorization})
	if err != nil {
		logger.Error("Content service startup failed", "error", err)
		os.Exit(1)
	}
	contentAPI, err := httpapi.NewContentAPI(logger, sessionMiddleware, contentService)
	if err != nil {
		logger.Error("Content HTTP API startup failed", "error", err)
		os.Exit(1)
	}
	contentCache, err := publiccache.New(logger, publiccache.Config{
		TTL: cfg.PublicCacheTTL, ClientMaxAge: cfg.PublicCacheClientMaxAge,
	})
	if err != nil {
		logger.Error("Public content cache startup failed", "error", err)
		os.Exit(1)
	}
	if err := contentAPI.ConfigurePublicCache(contentCache); err != nil {
		logger.Error("Public content cache HTTP startup failed", "error", err)
		os.Exit(1)
	}
	serverOptions = append(serverOptions, httpapi.WithContentAPI(contentAPI))
	blogService, err := content.NewPostgreSQLBlogService(db, gatewayContentAuthorizer{authorization: authorization})
	if err != nil {
		logger.Error("Content blog service startup failed", "error", err)
		os.Exit(1)
	}
	blogAPI, err := httpapi.NewBlogAPI(logger, sessionMiddleware, blogService)
	if err != nil {
		logger.Error("Content blog HTTP API startup failed", "error", err)
		os.Exit(1)
	}
	serverOptions = append(serverOptions, httpapi.WithBlogAPI(blogAPI))
	consultingLeads, err := consulting.NewPostgreSQLLeadService(db)
	if err != nil {
		logger.Error("Consulting lead service startup failed", "error", err)
		os.Exit(1)
	}
	consultingAPI, err := httpapi.NewConsultingAPI(logger, consultingLeads)
	if err != nil {
		logger.Error("Consulting HTTP API startup failed", "error", err)
		os.Exit(1)
	}
	consultingAdministration, err := consulting.NewPostgreSQLAdministrationService(db, gatewayConsultingAuthorizer{authorization: authorization})
	if err != nil {
		logger.Error("Consulting administration startup failed", "error", err)
		os.Exit(1)
	}
	if err := consultingAPI.ConfigureAdministration(sessionMiddleware, consultingAdministration); err != nil {
		logger.Error("Consulting administration HTTP startup failed", "error", err)
		os.Exit(1)
	}
	serverOptions = append(serverOptions, httpapi.WithConsultingAPI(consultingAPI))
	workforceAccess, err := workforceaccess.NewPostgreSQLService(db)
	if err != nil {
		logger.Error("Workforce access startup failed", "error", err)
		os.Exit(1)
	}
	workforceDirectory, err := identity.NewWorkforceDirectoryService(db)
	if err != nil {
		logger.Error("Workforce directory startup failed")
		os.Exit(1)
	}
	workforceAPI, err := httpapi.NewWorkforceAPI(logger, sessionMiddleware, workforceAccess, identityDelivery, telemetryRuntime, workforceDirectory)
	if err != nil {
		logger.Error("Workforce HTTP API startup failed", "error", err)
		os.Exit(1)
	}
	if !emailEnabled {
		logger.Warn("Workforce invitation delivery disabled", "reason", "explicit email configuration is not enabled")
	}
	serverOptions = append(serverOptions, httpapi.WithWorkforceAPI(workforceAPI))
	academyIdentity := gatewayAcademyIdentity{
		users: identity.NewUserRepository(db), authorization: authorization,
	}
	academyAdministration, err := academy.NewPostgreSQLAdministrationService(db, academyIdentity)
	if err != nil {
		logger.Error("Academy administration startup failed", "error", err)
		os.Exit(1)
	}
	academyApplications, err := academy.NewPostgreSQLApplicationEnrollmentService(db, academyIdentity)
	if err != nil {
		logger.Error("Academy application startup failed", "error", err)
		os.Exit(1)
	}
	academyAPI, err := httpapi.NewAcademyAPI(
		logger, sessionMiddleware, academyAdministration, academyApplications,
		academy.NewPostgreSQLAdministrationStore(db), checkoutAPI,
	)
	if err != nil {
		logger.Error("Academy HTTP API startup failed", "error", err)
		os.Exit(1)
	}
	manualPayments, err := billing.NewManualPaymentService(db, gatewayBillingAuthorizer{authorization: authorization})
	academyAPI.ConfigureInstructors(instructoradmin.New(db))
	if err := academyAPI.ConfigureWorkspace(academyAdministration); err != nil {
		logger.Error("Academy workspace HTTP startup failed", "error", err)
		os.Exit(1)
	}
	if cfg.AcademyQAFixturesEnabled {
		fixtures, err := academy.NewDevelopmentEnrollmentFixtures(db, academyIdentity)
		if err != nil {
			logger.Error("QA enrollment fixtures startup failed", "error", err)
			os.Exit(1)
		}
		if err := academyAPI.ConfigureDevelopmentFixtures(fixtures); err != nil {
			logger.Error("QA enrollment fixtures HTTP startup failed", "error", err)
			os.Exit(1)
		}
		logger.Warn("Development QA enrollment fixtures enabled", "cohort_code_prefix", "qa-")
	}
	if err != nil {
		logger.Error("Manual payment startup failed", "error", err)
		os.Exit(1)
	}
	if err := academyAPI.ConfigureManualPayments(manualPayments); err != nil {
		logger.Error("Manual payment HTTP startup failed", "error", err)
		os.Exit(1)
	}
	enrollmentBilling, err := enrollmentbilling.NewPostgreSQLService(db)
	if err != nil {
		logger.Error("Enrollment billing startup failed", "error", err)
		os.Exit(1)
	}
	if err := academyAPI.ConfigureEnrollmentBilling(enrollmentBilling); err != nil {
		logger.Error("Enrollment billing HTTP startup failed", "error", err)
		os.Exit(1)
	}
	academyCurriculum, err := academy.NewPostgreSQLCurriculumContentService(db, academyIdentity)
	if err != nil {
		logger.Error("Academy curriculum content startup failed", "error", err)
		os.Exit(1)
	}
	if err := academyAPI.ConfigureCurriculumContent(academyCurriculum); err != nil {
		logger.Error("Academy curriculum content HTTP startup failed", "error", err)
		os.Exit(1)
	}
	academyClassSessions, err := academy.NewPostgreSQLClassSessionService(db, academyIdentity)
	if err != nil {
		logger.Error("Academy class session startup failed", "error", err)
		os.Exit(1)
	}
	if err := academyAPI.ConfigureClassSessions(academyClassSessions); err != nil {
		logger.Error("Academy class session HTTP startup failed", "error", err)
		os.Exit(1)
	}
	academyAttendance, err := academy.NewPostgreSQLAttendanceService(db, academyIdentity)
	if err != nil {
		logger.Error("Academy attendance startup failed", "error", err)
		os.Exit(1)
	}
	if err := academyAPI.ConfigureAttendance(academyAttendance); err != nil {
		logger.Error("Academy attendance HTTP startup failed", "error", err)
		os.Exit(1)
	}
	academyAssignments, err := academy.NewPostgreSQLAssignmentService(db, academyIdentity)
	if err != nil {
		logger.Error("Academy assignment startup failed", "error", err)
		os.Exit(1)
	}
	mediaStorage, err := media.LoadS3(startupCtx, cfg.Environment)
	if err != nil {
		logger.Error("Private media configuration failed", "error", err)
		os.Exit(1)
	}
	academyAssignments.ConfigureMedia(mediaStorage)
	academyAPI.ConfigureAssignmentMedia(academyAssignments)
	if err := academyAPI.ConfigureAssignments(academyAssignments); err != nil {
		logger.Error("Academy assignment HTTP startup failed", "error", err)
		os.Exit(1)
	}
	academyLabs, err := academy.NewPostgreSQLLabService(db, academyIdentity)
	if err != nil {
		logger.Error("Academy lab startup failed", "error", err)
		os.Exit(1)
	}
	if err := academyAPI.ConfigureLabs(academyLabs); err != nil {
		logger.Error("Academy lab HTTP startup failed", "error", err)
		os.Exit(1)
	}
	academyDiscussions, err := academy.NewPostgreSQLDiscussionService(db, academyIdentity)
	if err != nil {
		logger.Error("Academy discussion startup failed", "error", err)
		os.Exit(1)
	}
	if err := academyAPI.ConfigureDiscussions(academyDiscussions); err != nil {
		logger.Error("Academy discussion HTTP startup failed", "error", err)
		os.Exit(1)
	}
	academyNotifications, err := academy.NewPostgreSQLNotificationService(db)
	if err != nil {
		logger.Error("Academy notification startup failed", "error", err)
		os.Exit(1)
	}
	if err := academyAPI.ConfigureNotifications(academyNotifications); err != nil {
		logger.Error("Academy notification HTTP startup failed", "error", err)
		os.Exit(1)
	}
	academyDiscipline, err := academy.NewPostgreSQLDisciplineService(db, academyIdentity)
	if err != nil {
		logger.Error("Academy discipline startup failed", "error", err)
		os.Exit(1)
	}
	if err := academyAPI.ConfigureDiscipline(academyDiscipline); err != nil {
		logger.Error("Academy discipline HTTP startup failed", "error", err)
		os.Exit(1)
	}
	academyCapstones, err := academy.NewPostgreSQLCapstoneService(db, academyIdentity)
	if err != nil {
		logger.Error("Academy capstone startup failed", "error", err)
		os.Exit(1)
	}
	if err := academyAPI.ConfigureCapstones(academyCapstones); err != nil {
		logger.Error("Academy capstone HTTP startup failed", "error", err)
		os.Exit(1)
	}
	if err := academyAPI.ConfigureLearningHistory(academy.NewLearningHistoryService(db)); err != nil {
		logger.Error("Academy historical learning HTTP startup failed", "error", err)
		os.Exit(1)
	}
	legacyLearning := academy.NewLearningHistoryService(db)
	legacyLearning.ConfigureMedia(mediaStorage, strings.TrimSpace(os.Getenv("MEDIA_S3_BUCKET")))
	if err := academyAPI.ConfigureHistoricalFiles(legacyLearning); err != nil {
		logger.Error("Historical files startup failed", "error", err)
		os.Exit(1)
	}
	if err := academyAPI.ConfigureAssignmentHistory(legacyLearning); err != nil {
		logger.Error("Academy historical assignment HTTP startup failed", "error", err)
		os.Exit(1)
	}
	if err := academyAPI.ConfigureCertificates(academy.NewCertificateService(academy.NewPostgreSQLCapstoneStore(db))); err != nil {
		logger.Error("Academy certificate HTTP startup failed", "error", err)
		os.Exit(1)
	}
	academyReporting, err := academy.NewPostgreSQLReportingService(db, academyIdentity)
	if err != nil {
		logger.Error("Academy reporting startup failed", "error", err)
		os.Exit(1)
	}
	if err := academyAPI.ConfigureReporting(academyReporting); err != nil {
		logger.Error("Academy reporting HTTP startup failed", "error", err)
		os.Exit(1)
	}
	applicantAccess, err := identity.NewPostgreSQLApplicantAccessService(db, recovery)
	if err != nil {
		logger.Error("Applicant access startup failed", "error", err)
		os.Exit(1)
	}
	academyAPI.ConfigurePaymentRecovery(paymentRecovery, identity.NewApplicantAccountEntry(db))
	academyAPI.ConfigureBrowserCSRFRecovery(authentication)
	if err := academyAPI.ConfigureApplicantAccess(browserPolicy, applicantAccess, applicantAccessDelivery); err != nil {
		logger.Error("Applicant access HTTP startup failed", "error", err)
		os.Exit(1)
	}
	if applicantAccessDelivery == nil {
		logger.Warn("Applicant access email delivery disabled", "reason", "explicit email configuration is not enabled")
	}
	serverOptions = append(serverOptions, httpapi.WithAcademyAPI(academyAPI))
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
		cacheStore, err := publiccache.NewRedisStore(redisClient)
		if err != nil {
			logger.Error("Public content Redis cache startup failed", "error", err)
			os.Exit(1)
		}
		if err := contentCache.SetStore(cacheStore); err != nil {
			logger.Error("Public content Redis cache attachment failed", "error", err)
			os.Exit(1)
		}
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
			"Redis distributed caching and rate limiting disabled",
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

type gatewayAcademyIdentity struct {
	users         *identity.UserRepository
	authorization *identity.AuthorizationService
}

func (port gatewayAcademyIdentity) IsEligibleApplicant(ctx context.Context, userID academy.UserID) (bool, error) {
	user, err := port.users.FindByID(ctx, identity.UserID(userID))
	if errors.Is(err, identity.ErrUserNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return user.Status == identity.UserStatusPending || user.Status == identity.UserStatusActive, nil
}

func (port gatewayAcademyIdentity) HasPermission(ctx context.Context, userID academy.UserID, permission string) (bool, error) {
	return port.authorization.HasPermission(ctx, identity.UserID(userID), permission)
}

type gatewayBillingAuthorizer struct {
	authorization *identity.AuthorizationService
}

type gatewayContentAuthorizer struct {
	authorization *identity.AuthorizationService
}

type gatewayConsultingAuthorizer struct {
	authorization *identity.AuthorizationService
}

func (port gatewayContentAuthorizer) HasPermission(ctx context.Context, userID content.UserID, permission string) (bool, error) {
	return port.authorization.HasPermission(ctx, identity.UserID(userID), permission)
}

func (port gatewayConsultingAuthorizer) HasPermission(ctx context.Context, userID consulting.UserID, permission string) (bool, error) {
	return port.authorization.HasPermission(ctx, identity.UserID(userID), permission)
}

func (port gatewayBillingAuthorizer) HasPermission(ctx context.Context, userID billing.UserID, permission string) (bool, error) {
	return port.authorization.HasPermission(ctx, identity.UserID(userID), permission)
}

// App origins select separate opaque cookies; they never grant product permissions.
func browserSessionAppOrigins(environment string) map[string]string {
	origins := make(map[string]string)
	for _, app := range []string{"academy", "admin"} {
		configured := os.Getenv(strings.ToUpper(app) + "_SESSION_ORIGINS")
		if configured == "" {
			configured = os.Getenv("IDENTITY_EMAIL_" + strings.ToUpper(app) + "_BASE_URL")
		}
		if configured == "" && (environment == "development" || environment == "test") {
			if app == "academy" {
				configured = "http://localhost:3000"
			} else {
				configured = "http://localhost:3001"
			}
		}
		for _, origin := range strings.Split(configured, ",") {
			origin = strings.TrimSpace(origin)
			if origin != "" {
				if existing, exists := origins[origin]; exists && existing != app {
					origins[origin] = "ambiguous"
				} else {
					origins[origin] = app
				}
			}
		}
	}
	return origins
}
