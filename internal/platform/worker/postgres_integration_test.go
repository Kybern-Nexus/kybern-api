package worker_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/worker"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

func TestWorkerRuntimeProcessesRegisteredEventsAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(
		t,
		integration.WithMigrations(migrations.Files),
	)

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	pool := testDatabase.OpenPool(t)

	const (
		registeredType   = "platform.worker.integration.v1"
		unregisteredType = "platform.worker.unregistered.v1"
		successSubject   = "worker:success"
		failureSubject   = "worker:failure"
		unhandledSubject = "worker:unhandled"
	)
	enqueueWorkerEvents(t, ctx, pool, []outbox.Event{
		workerIntegrationEvent(registeredType, successSubject),
		workerIntegrationEvent(registeredType, failureSubject),
		workerIntegrationEvent(unregisteredType, unhandledSubject),
	})

	var successCalls atomic.Int32
	var failureCalls atomic.Int32
	registry := worker.NewRegistry()
	if err := registry.Register(
		registeredType,
		worker.HandlerFunc(func(
			_ context.Context,
			event outbox.StoredEvent,
		) error {
			switch event.Subject {
			case successSubject:
				successCalls.Add(1)
				return nil
			case failureSubject:
				failureCalls.Add(1)
				return errors.New("deliberate integration failure")
			default:
				return fmt.Errorf("unexpected subject %q", event.Subject)
			}
		}),
	); err != nil {
		t.Fatalf("register integration handler: %v", err)
	}

	config := worker.DefaultConfig("worker-postgres-integration")
	config.BatchSize = 2
	config.PollInterval = 10 * time.Millisecond
	config.LockTimeout = time.Second
	config.HandlerTimeout = 250 * time.Millisecond
	config.OperationTimeout = time.Second
	config.MaxAttempts = 2
	config.RetryBaseDelay = 10 * time.Millisecond
	config.RetryMaxDelay = 10 * time.Millisecond

	runtime, err := worker.NewRuntime(
		outbox.NewDeliveryRepository(pool),
		registry,
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		config,
	)
	if err != nil {
		t.Fatalf("create worker runtime: %v", err)
	}

	runCtx, stopRuntime := context.WithCancel(ctx)
	runDone := make(chan error, 1)
	go func() {
		runDone <- runtime.Run(runCtx)
	}()

	waitForWorkerStates(
		t,
		ctx,
		pool,
		successSubject,
		failureSubject,
		unhandledSubject,
	)
	stopRuntime()
	select {
	case err := <-runDone:
		if err != nil {
			t.Fatalf("worker runtime: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("worker runtime did not stop")
	}

	if got := successCalls.Load(); got != 1 {
		t.Errorf("successful handler calls = %d, want 1", got)
	}
	if got := failureCalls.Load(); got != 2 {
		t.Errorf("failing handler calls = %d, want 2", got)
	}
}

func workerIntegrationEvent(eventType string, subject string) outbox.Event {
	return outbox.Event{
		Type:       eventType,
		Version:    1,
		Source:     "worker-integration-test",
		Subject:    subject,
		Payload:    json.RawMessage(`{"integration":true}`),
		OccurredAt: time.Now().UTC(),
	}
}

func enqueueWorkerEvents(
	t *testing.T,
	ctx context.Context,
	pool *database.Pool,
	events []outbox.Event,
) {
	t.Helper()

	if err := pool.WithinTransaction(
		ctx,
		func(tx database.Transaction) error {
			repository := outbox.NewRepository(tx)
			for _, event := range events {
				if _, err := repository.Enqueue(ctx, event); err != nil {
					return err
				}
			}
			return nil
		},
	); err != nil {
		t.Fatalf("enqueue worker events: %v", err)
	}
}

func waitForWorkerStates(
	t *testing.T,
	ctx context.Context,
	pool *database.Pool,
	successSubject string,
	failureSubject string,
	unhandledSubject string,
) {
	t.Helper()

	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()

	for {
		var (
			successStatus     string
			successAttempts   int
			failureStatus     string
			failureAttempts   int
			unhandledStatus   string
			unhandledAttempts int
		)
		err := pool.QueryRow(
			ctx,
			`SELECT
			    MAX(status) FILTER (WHERE subject = $1),
			    MAX(attempts) FILTER (WHERE subject = $1),
			    MAX(status) FILTER (WHERE subject = $2),
			    MAX(attempts) FILTER (WHERE subject = $2),
			    MAX(status) FILTER (WHERE subject = $3),
			    MAX(attempts) FILTER (WHERE subject = $3)
			 FROM shared.outbox_events`,
			successSubject,
			failureSubject,
			unhandledSubject,
		).Scan(
			&successStatus,
			&successAttempts,
			&failureStatus,
			&failureAttempts,
			&unhandledStatus,
			&unhandledAttempts,
		)
		if err != nil {
			t.Fatalf("query worker delivery states: %v", err)
		}
		if successStatus == outbox.StatusCompleted &&
			successAttempts == 1 &&
			failureStatus == outbox.StatusFailed &&
			failureAttempts == 2 &&
			unhandledStatus == outbox.StatusPending &&
			unhandledAttempts == 0 {
			return
		}

		select {
		case <-ctx.Done():
			t.Fatalf("wait for worker states: %v", ctx.Err())
		case <-deadline.C:
			t.Fatalf(
				"worker states = success %s/%d, failure %s/%d, "+
					"unhandled %s/%d",
				successStatus,
				successAttempts,
				failureStatus,
				failureAttempts,
				unhandledStatus,
				unhandledAttempts,
			)
		case <-ticker.C:
		}
	}
}
