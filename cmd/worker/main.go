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

	"github.com/Kybern-Nexus/kybern-api/internal/platform/config"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/logging"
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

	registry := platformworker.NewRegistry()
	if err := registerHandlers(registry); err != nil {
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

	logger.Info(
		"worker started",
		"environment", cfg.Environment,
		"worker_id", workerID,
		"registered_handlers", registry.Len(),
	)

	if err := runtime.Run(ctx); err != nil {
		logger.Error("worker stopped unexpectedly", "error", err)
		os.Exit(1)
	}

	logger.Info("worker stopped")
}

func registerHandlers(registry *platformworker.Registry) error {
	// Business-module handlers are registered here as their event-consuming
	// use cases are implemented. An empty registry is safe: the runtime does not
	// claim event types it cannot handle.
	if registry == nil {
		return errors.New("worker registry is required")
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
