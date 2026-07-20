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

	"github.com/Kybern-Nexus/kybern-api/internal/platform/logging"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

const usage = `Usage:
  migrate up [steps]  Apply all pending migrations or at most steps migrations
  migrate down steps  Revert exactly steps migrations
  migrate version     Print the current migration version
`

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) (exitCode int) {
	command, err := migration.ParseCommand(args)
	if errors.Is(err, migration.ErrHelp) {
		fmt.Fprint(os.Stdout, usage)
		return 0
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n\n%s", err, usage)
		return 2
	}

	environment := os.Getenv("APP_ENV")
	if environment == "" {
		environment = "development"
	}
	logger := logging.New(environment)
	slog.SetDefault(logger)

	engine, err := migration.New(os.Getenv("DATABASE_URL"), migrations.Files)
	if err != nil {
		logger.Error("migration setup failed", "error", err)
		return 1
	}
	defer func() {
		if err := engine.Close(); err != nil {
			logger.Error("migration resources failed to close", "error", err)
			if exitCode == 0 {
				exitCode = 1
			}
		}
	}()

	ctx, stop := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer stop()

	startedAt := time.Now()
	logger.Info(
		"migration started",
		"direction", command.Direction,
		"steps", command.Steps,
	)

	state, err := engine.Run(ctx, command)
	if err != nil {
		logger.Error(
			"migration failed",
			"direction", command.Direction,
			"steps", command.Steps,
			"duration", time.Since(startedAt),
			"error", err,
		)
		return 1
	}

	if state.Empty {
		logger.Info(
			"migration completed",
			"direction", command.Direction,
			"steps", command.Steps,
			"duration", time.Since(startedAt),
			"version", "none",
			"dirty", false,
		)
		return 0
	}

	logger.Info(
		"migration completed",
		"direction", command.Direction,
		"steps", command.Steps,
		"duration", time.Since(startedAt),
		"version", state.Version,
		"dirty", state.Dirty,
	)
	return 0
}
