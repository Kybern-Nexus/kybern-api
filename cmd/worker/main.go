package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/consulting"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/adminnotification"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/consultingnotification"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/enrollmentnotification"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/installmentbilling"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/paidenrollment"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/config"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/logging"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/notification"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/notification/resend"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
	platformworker "github.com/Kybern-Nexus/kybern-api/internal/platform/worker"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		slog.Error("invalid configuration", "error", err)
		os.Exit(1)
	}

	logger := logging.New(cfg.Environment)
	slog.SetDefault(logger)

	startupCtx, startupCancel := context.WithTimeout(
		context.Background(),
		10*time.Second,
	)
	defer startupCancel()

	db, err := database.Open(startupCtx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("database startup failed", "error", err)
		os.Exit(1)
	}
	defer db.Close()

	ctx, stop := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer stop()

	var sender notification.Sender
	emailConfig, emailEnabled, err := resend.Load(os.Getenv)
	if err != nil {
		logger.Error("invalid email notification configuration", "error", err)
		os.Exit(1)
	}
	if emailEnabled {
		sender, err = resend.New(emailConfig, nil)
		if err != nil {
			logger.Error("email sender initialization failed", "error", err)
			os.Exit(1)
		}
	} else {
		logger.Warn(
			"outbound notification delivery disabled",
			"reason", "a notification adapter is not configured",
		)
	}

	registry := platformworker.NewRegistry()
	if err := registerHandlers(registry, db, notificationDependencies{
		sender:              sender,
		consultingRecipient: os.Getenv("CONSULTING_NOTIFICATION_RECIPIENT"),
	}); err != nil {
		logger.Error("worker handler registration failed", "error", err)
		os.Exit(1)
	}

	workerID := os.Getenv("WORKER_ID")
	if workerID == "" {
		workerID = defaultWorkerID()
	}
	workerConfig := platformworker.DefaultConfig(workerID)
	workerConfig.HandlerTimeout = cfg.ShutdownTimeout
	if workerConfig.LockTimeout < 3*cfg.ShutdownTimeout {
		workerConfig.LockTimeout = 3 * cfg.ShutdownTimeout
	}

	runtime, err := platformworker.NewRuntime(
		outbox.NewDeliveryRepository(db),
		registry,
		logger,
		workerConfig,
	)
	if err != nil {
		logger.Error("worker runtime configuration failed", "error", err)
		os.Exit(1)
	}
	retentionConfig := academy.DefaultApplicationDraftRetentionConfig()
	retentionConfig.InactiveAfter = cfg.ApplicationDraftInactiveAfter
	retentionConfig.PurgeAfter = cfg.ApplicationDraftPurgeAfter
	retentionConfig.PollInterval = cfg.ApplicationDraftCleanupInterval
	retentionConfig.BatchSize = cfg.ApplicationDraftCleanupBatchSize
	retentionRuntime, err := academy.NewApplicationDraftRetentionRuntime(
		academy.NewPostgreSQLApplicationEnrollmentStore(db), logger, retentionConfig,
	)
	if err != nil {
		logger.Error("application draft retention configuration failed", "error", err)
		os.Exit(1)
	}
	installmentRuntime, err := installmentbilling.NewRuntime(db, logger)
	if err != nil {
		logger.Error("installment overdue runtime configuration failed", "error", err)
		os.Exit(1)
	}

	logger.Info(
		"worker started",
		"environment", cfg.Environment,
		"worker_id", workerID,
		"registered_handlers", registry.Len(),
		"application_draft_inactive_after", retentionConfig.InactiveAfter,
		"application_draft_purge_after", retentionConfig.PurgeAfter,
	)

	if err := runRuntimes(ctx, runtime, retentionRuntime, installmentRuntime); err != nil {
		logger.Error("worker stopped unexpectedly", "error", err)
		os.Exit(1)
	}

	logger.Info("worker stopped")
}

type backgroundRuntime interface {
	Run(context.Context) error
}

func runRuntimes(ctx context.Context, runtimes ...backgroundRuntime) error {
	if ctx == nil {
		return errors.New("worker context is required")
	}
	if len(runtimes) == 0 {
		return errors.New("at least one worker runtime is required")
	}
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	errorsByRuntime := make(chan error, len(runtimes))
	for _, runtime := range runtimes {
		if runtime == nil {
			return errors.New("worker runtime is required")
		}
		go func(runtime backgroundRuntime) {
			errorsByRuntime <- runtime.Run(runCtx)
		}(runtime)
	}
	firstErr := <-errorsByRuntime
	cancel()
	allErrors := []error{firstErr}
	for range len(runtimes) - 1 {
		allErrors = append(allErrors, <-errorsByRuntime)
	}
	return errors.Join(allErrors...)
}

func registerHandlers(
	registry *platformworker.Registry,
	db paidenrollment.Database,
	dependencies notificationDependencies,
) error {
	if registry == nil {
		return errors.New("worker registry is required")
	}
	if db == nil {
		return errors.New("worker handler database is required")
	}
	installments, err := installmentbilling.NewHandler(db)
	if err != nil {
		return fmt.Errorf("create installment reconciliation handler: %w", err)
	}
	handler, err := paidenrollment.NewPostgreSQLHandlerWithPolicy(db, installments)
	if err != nil {
		return fmt.Errorf("create paid enrollment handler: %w", err)
	}
	if err := registry.Register(billing.PaymentReceivedEventType, sequentialHandlers{installments, handler}); err != nil {
		return fmt.Errorf("register paid enrollment handler: %w", err)
	}
	projection, err := academy.NewNotificationProjectionHandler(db)
	if err != nil {
		return fmt.Errorf("create Academy notification projection handler: %w", err)
	}
	adminProjection, err := adminnotification.NewHandler(db)
	if err != nil {
		return err
	}
	adminTypes := map[string]bool{}
	for _, kind := range adminnotification.EventTypes {
		adminTypes[kind] = true
	}
	for _, eventType := range academy.NotificationEventTypes {
		if eventType == academy.AcademyEnrollmentActivatedEventType && dependencies.sender == nil {
			// One outbox row currently has one completion state. Keep activation
			// events unclaimed until both the durable inbox projection and the
			// ENR-006 setup delivery can complete before acknowledgement.
			continue
		}
		var eventHandler platformworker.Handler = projection
		if eventType == academy.AcademyEnrollmentActivatedEventType && dependencies.sender != nil {
			deliveryHandler, deliveryErr := enrollmentnotification.NewPostgreSQLHandler(db, dependencies.sender)
			if deliveryErr != nil {
				return fmt.Errorf("create enrollment notification handler: %w", deliveryErr)
			}
			eventHandler = sequentialHandlers{projection, deliveryHandler}
		}
		if adminTypes[eventType] {
			eventHandler = sequentialHandlers{eventHandler, adminProjection}
			delete(adminTypes, eventType)
		}
		if err := registry.Register(eventType, eventHandler); err != nil {
			return fmt.Errorf("register Academy notification handler for %s: %w", eventType, err)
		}
	}
	if dependencies.consultingRecipient != "" {
		if dependencies.sender == nil {
			return errors.New("Consulting notification recipient requires a notification sender")
		}
		handler, err := consultingnotification.NewPostgreSQLHandler(
			db, dependencies.sender, dependencies.consultingRecipient,
		)
		if err != nil {
			return fmt.Errorf("create Consulting notification handler: %w", err)
		}
		if err := registry.Register(consulting.LeadCreatedEventType, sequentialHandlers{adminProjection, handler}); err != nil {
			return fmt.Errorf("register Consulting notification handler: %w", err)
		}
	}
	if dependencies.consultingRecipient != "" {
		delete(adminTypes, consulting.LeadCreatedEventType)
	}
	for eventType := range adminTypes {
		if err := registry.Register(eventType, adminProjection); err != nil {
			return err
		}
	}
	return nil
}

type notificationDependencies struct {
	sender              notification.Sender
	consultingRecipient string
}

type sequentialHandlers []platformworker.Handler

func (handlers sequentialHandlers) Handle(ctx context.Context, event outbox.StoredEvent) error {
	for _, handler := range handlers {
		if err := handler.Handle(ctx, event); err != nil {
			return err
		}
	}
	return nil
}

func defaultWorkerID() string {
	hostname, err := os.Hostname()
	if err != nil || hostname == "" {
		hostname = "worker"
	}
	return fmt.Sprintf("%s-%d", hostname, os.Getpid())
}
