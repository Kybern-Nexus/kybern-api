package worker

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
)

func TestRuntimePollClaimsOnlyRegisteredTypesAndCompletes(t *testing.T) {
	t.Parallel()

	registry := NewRegistry()
	handled := make(chan outbox.StoredEvent, 1)
	if err := registry.Register(
		"platform.worker.test.v1",
		HandlerFunc(func(_ context.Context, event outbox.StoredEvent) error {
			handled <- event
			return nil
		}),
	); err != nil {
		t.Fatalf("register handler: %v", err)
	}

	fixedNow := time.Date(2026, time.July, 20, 12, 0, 0, 0, time.UTC)
	event := workerTestEvent("event-1", "platform.worker.test.v1", 1)
	store := &fakeDeliveryStore{
		claimFn: func(
			_ context.Context,
			request outbox.ClaimRequest,
		) ([]outbox.StoredEvent, error) {
			return []outbox.StoredEvent{event}, nil
		},
		completeFn: func(
			_ context.Context,
			eventID string,
			workerID string,
			completedAt time.Time,
		) (outbox.DeliveryState, error) {
			if eventID != event.ID ||
				workerID != "worker-test" ||
				!completedAt.Equal(fixedNow) {
				t.Errorf(
					"completion = %q/%q/%v",
					eventID,
					workerID,
					completedAt,
				)
			}
			return outbox.DeliveryState{
				Status:   outbox.StatusCompleted,
				Attempts: 1,
			}, nil
		},
	}
	runtime := newTestRuntime(t, store, registry, io.Discard)
	runtime.now = func() time.Time { return fixedNow }

	if err := runtime.poll(context.Background()); err != nil {
		t.Fatalf("poll: %v", err)
	}

	select {
	case got := <-handled:
		if got.ID != event.ID {
			t.Fatalf("handled event ID = %q, want %q", got.ID, event.ID)
		}
	default:
		t.Fatal("registered handler was not called")
	}

	requests, completions, failures := store.counts()
	if len(requests) != 1 ||
		len(requests[0].EventTypes) != 1 ||
		requests[0].EventTypes[0] != "platform.worker.test.v1" {
		t.Fatalf("claim requests = %+v", requests)
	}
	if completions != 1 || failures != 0 {
		t.Fatalf(
			"completion/failure calls = %d/%d, want 1/0",
			completions,
			failures,
		)
	}
}

func TestRuntimeWithNoHandlersDoesNotClaim(t *testing.T) {
	t.Parallel()

	store := &fakeDeliveryStore{}
	runtime := newTestRuntime(t, store, NewRegistry(), io.Discard)

	if err := runtime.poll(context.Background()); err != nil {
		t.Fatalf("poll: %v", err)
	}
	requests, _, _ := store.counts()
	if len(requests) != 0 {
		t.Fatalf("claim request count = %d, want 0", len(requests))
	}
}

func TestRuntimeSchedulesHandlerFailureForRetry(t *testing.T) {
	t.Parallel()

	handlerErr := errors.New("temporary downstream failure")
	registry := NewRegistry()
	if err := registry.Register(
		"platform.worker.retry.v1",
		HandlerFunc(func(context.Context, outbox.StoredEvent) error {
			return handlerErr
		}),
	); err != nil {
		t.Fatalf("register handler: %v", err)
	}

	fixedNow := time.Date(2026, time.July, 20, 13, 0, 0, 0, time.UTC)
	store := &fakeDeliveryStore{
		failureFn: func(
			_ context.Context,
			request outbox.FailureRequest,
		) (outbox.DeliveryState, error) {
			wantRetryAt := fixedNow.Add(2 * time.Second)
			if request.EventID != "event-retry" ||
				request.WorkerID != "worker-test" ||
				!request.FailedAt.Equal(fixedNow) ||
				!request.RetryAt.Equal(wantRetryAt) ||
				request.MaxAttempts != 5 {
				t.Errorf("failure request = %+v", request)
			}
			return outbox.DeliveryState{
				Status:      outbox.StatusPending,
				Attempts:    2,
				AvailableAt: wantRetryAt,
			}, nil
		},
	}
	runtime := newTestRuntime(t, store, registry, io.Discard)
	runtime.now = func() time.Time { return fixedNow }

	event := workerTestEvent("event-retry", "platform.worker.retry.v1", 2)
	if err := runtime.processEvent(context.Background(), event); err != nil {
		t.Fatalf("process event: %v", err)
	}

	_, completions, failures := store.counts()
	if completions != 0 || failures != 1 {
		t.Fatalf(
			"completion/failure calls = %d/%d, want 0/1",
			completions,
			failures,
		)
	}
}

func TestRuntimeRecoversPanicAndLogsTerminalFailure(t *testing.T) {
	t.Parallel()

	registry := NewRegistry()
	if err := registry.Register(
		"platform.worker.panic.v1",
		HandlerFunc(func(context.Context, outbox.StoredEvent) error {
			panic("handler exploded")
		}),
	); err != nil {
		t.Fatalf("register handler: %v", err)
	}

	var logs bytes.Buffer
	store := &fakeDeliveryStore{
		failureFn: func(
			_ context.Context,
			request outbox.FailureRequest,
		) (outbox.DeliveryState, error) {
			return outbox.DeliveryState{
				Status:   outbox.StatusFailed,
				Attempts: request.MaxAttempts,
			}, nil
		},
	}
	runtime := newTestRuntime(t, store, registry, &logs)
	event := workerTestEvent("event-panic", "platform.worker.panic.v1", 5)

	if err := runtime.processEvent(context.Background(), event); err != nil {
		t.Fatalf("process panicking handler: %v", err)
	}
	if !strings.Contains(logs.String(), "outbox event failed permanently") ||
		!strings.Contains(logs.String(), "handler panic") {
		t.Fatalf("terminal failure log = %q", logs.String())
	}
}

func TestRuntimeWaitsForActiveBatchDuringShutdown(t *testing.T) {
	t.Parallel()

	handlerStarted := make(chan struct{})
	releaseHandler := make(chan struct{})
	registry := NewRegistry()
	if err := registry.Register(
		"platform.worker.shutdown.v1",
		HandlerFunc(func(context.Context, outbox.StoredEvent) error {
			close(handlerStarted)
			<-releaseHandler
			return nil
		}),
	); err != nil {
		t.Fatalf("register handler: %v", err)
	}

	var claimCalls int
	var claimMu sync.Mutex
	store := &fakeDeliveryStore{
		claimFn: func(
			_ context.Context,
			_ outbox.ClaimRequest,
		) ([]outbox.StoredEvent, error) {
			claimMu.Lock()
			defer claimMu.Unlock()
			claimCalls++
			if claimCalls == 1 {
				return []outbox.StoredEvent{
					workerTestEvent(
						"event-shutdown",
						"platform.worker.shutdown.v1",
						1,
					),
				}, nil
			}
			return nil, nil
		},
	}
	runtime := newTestRuntime(t, store, registry, io.Discard)
	runtime.config.PollInterval = time.Millisecond

	ctx, cancel := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() {
		runDone <- runtime.Run(ctx)
	}()

	select {
	case <-handlerStarted:
	case <-time.After(time.Second):
		t.Fatal("handler did not start")
	}
	cancel()

	select {
	case err := <-runDone:
		t.Fatalf("runtime returned before active handler completed: %v", err)
	case <-time.After(25 * time.Millisecond):
	}

	close(releaseHandler)
	select {
	case err := <-runDone:
		if err != nil {
			t.Fatalf("runtime shutdown: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("runtime did not finish after active handler completed")
	}
}

func TestRuntimeCancellationDuringClaimIsGraceful(t *testing.T) {
	t.Parallel()

	registry := NewRegistry()
	if err := registry.Register(
		"platform.worker.shutdown.v1",
		HandlerFunc(func(context.Context, outbox.StoredEvent) error {
			return nil
		}),
	); err != nil {
		t.Fatalf("register handler: %v", err)
	}

	claimStarted := make(chan struct{})
	store := &fakeDeliveryStore{
		claimFn: func(
			ctx context.Context,
			_ outbox.ClaimRequest,
		) ([]outbox.StoredEvent, error) {
			close(claimStarted)
			<-ctx.Done()
			return nil, ctx.Err()
		},
	}
	runtime := newTestRuntime(t, store, registry, io.Discard)

	ctx, cancel := context.WithCancel(context.Background())
	runDone := make(chan error, 1)
	go func() {
		runDone <- runtime.Run(ctx)
	}()

	select {
	case <-claimStarted:
	case <-time.After(time.Second):
		t.Fatal("claim did not start")
	}
	cancel()

	select {
	case err := <-runDone:
		if err != nil {
			t.Fatalf("runtime shutdown: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("runtime did not stop after claim cancellation")
	}
}

func TestRuntimeHandlerTimeoutIsRecorded(t *testing.T) {
	t.Parallel()

	registry := NewRegistry()
	if err := registry.Register(
		"platform.worker.timeout.v1",
		HandlerFunc(func(ctx context.Context, _ outbox.StoredEvent) error {
			<-ctx.Done()
			return ctx.Err()
		}),
	); err != nil {
		t.Fatalf("register handler: %v", err)
	}

	store := &fakeDeliveryStore{
		failureFn: func(
			_ context.Context,
			_ outbox.FailureRequest,
		) (outbox.DeliveryState, error) {
			return outbox.DeliveryState{
				Status:   outbox.StatusPending,
				Attempts: 1,
			}, nil
		},
	}
	runtime := newTestRuntime(t, store, registry, io.Discard)
	runtime.config.HandlerTimeout = 10 * time.Millisecond

	if err := runtime.processEvent(
		context.Background(),
		workerTestEvent("event-timeout", "platform.worker.timeout.v1", 1),
	); err != nil {
		t.Fatalf("process timed-out handler: %v", err)
	}
	_, completions, failures := store.counts()
	if completions != 0 || failures != 1 {
		t.Fatalf(
			"completion/failure calls = %d/%d, want 0/1",
			completions,
			failures,
		)
	}
}

func TestRuntimeRejectsInvalidConfiguration(t *testing.T) {
	t.Parallel()

	valid := DefaultConfig("worker-test")
	tests := map[string]func(*Config){
		"worker ID":       func(config *Config) { config.WorkerID = "" },
		"batch size":      func(config *Config) { config.BatchSize = 0 },
		"maximum batch":   func(config *Config) { config.BatchSize = 101 },
		"poll interval":   func(config *Config) { config.PollInterval = 0 },
		"lock timeout":    func(config *Config) { config.LockTimeout = 0 },
		"handler timeout": func(config *Config) { config.HandlerTimeout = 0 },
		"handler lock": func(config *Config) {
			config.HandlerTimeout = config.LockTimeout + time.Second
		},
		"operation timeout": func(config *Config) {
			config.OperationTimeout = 0
		},
		"attempts":   func(config *Config) { config.MaxAttempts = 0 },
		"base delay": func(config *Config) { config.RetryBaseDelay = 0 },
		"maximum delay": func(config *Config) {
			config.RetryMaxDelay = config.RetryBaseDelay - time.Nanosecond
		},
	}

	for name, mutate := range tests {
		name, mutate := name, mutate
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			config := valid
			mutate(&config)
			_, err := NewRuntime(
				&fakeDeliveryStore{},
				NewRegistry(),
				slog.New(slog.NewTextHandler(io.Discard, nil)),
				config,
			)
			if !errors.Is(err, ErrInvalidConfig) {
				t.Fatalf("configuration error = %v", err)
			}
		})
	}
}

func TestRuntimeRetryDelayIsExponentialAndCapped(t *testing.T) {
	t.Parallel()

	runtime := newTestRuntime(
		t,
		&fakeDeliveryStore{},
		NewRegistry(),
		io.Discard,
	)
	runtime.config.RetryBaseDelay = time.Second
	runtime.config.RetryMaxDelay = 5 * time.Second

	for attempt, want := range map[int]time.Duration{
		1: time.Second,
		2: 2 * time.Second,
		3: 4 * time.Second,
		4: 5 * time.Second,
		8: 5 * time.Second,
	} {
		if got := runtime.retryDelay(attempt); got != want {
			t.Errorf(
				"attempt %d retry delay = %v, want %v",
				attempt,
				got,
				want,
			)
		}
	}
}

type fakeDeliveryStore struct {
	mu              sync.Mutex
	claimRequests   []outbox.ClaimRequest
	completionCalls int
	failureCalls    int
	claimFn         func(
		context.Context,
		outbox.ClaimRequest,
	) ([]outbox.StoredEvent, error)
	completeFn func(
		context.Context,
		string,
		string,
		time.Time,
	) (outbox.DeliveryState, error)
	failureFn func(
		context.Context,
		outbox.FailureRequest,
	) (outbox.DeliveryState, error)
}

func (store *fakeDeliveryStore) ClaimBatch(
	ctx context.Context,
	request outbox.ClaimRequest,
) ([]outbox.StoredEvent, error) {
	store.mu.Lock()
	store.claimRequests = append(store.claimRequests, request)
	claimFn := store.claimFn
	store.mu.Unlock()
	if claimFn == nil {
		return nil, nil
	}
	return claimFn(ctx, request)
}

func (store *fakeDeliveryStore) MarkCompleted(
	ctx context.Context,
	eventID string,
	workerID string,
	completedAt time.Time,
) (outbox.DeliveryState, error) {
	store.mu.Lock()
	store.completionCalls++
	completeFn := store.completeFn
	store.mu.Unlock()
	if completeFn == nil {
		return outbox.DeliveryState{
			Status:   outbox.StatusCompleted,
			Attempts: 1,
		}, nil
	}
	return completeFn(ctx, eventID, workerID, completedAt)
}

func (store *fakeDeliveryStore) RecordFailure(
	ctx context.Context,
	request outbox.FailureRequest,
) (outbox.DeliveryState, error) {
	store.mu.Lock()
	store.failureCalls++
	failureFn := store.failureFn
	store.mu.Unlock()
	if failureFn == nil {
		return outbox.DeliveryState{
			Status:      outbox.StatusPending,
			Attempts:    1,
			AvailableAt: request.RetryAt,
		}, nil
	}
	return failureFn(ctx, request)
}

func (store *fakeDeliveryStore) counts() (
	[]outbox.ClaimRequest,
	int,
	int,
) {
	store.mu.Lock()
	defer store.mu.Unlock()

	requests := append([]outbox.ClaimRequest(nil), store.claimRequests...)
	return requests, store.completionCalls, store.failureCalls
}

func newTestRuntime(
	t *testing.T,
	store DeliveryStore,
	registry *Registry,
	logOutput io.Writer,
) *Runtime {
	t.Helper()

	config := DefaultConfig("worker-test")
	runtime, err := NewRuntime(
		store,
		registry,
		slog.New(slog.NewTextHandler(logOutput, nil)),
		config,
	)
	if err != nil {
		t.Fatalf("create runtime: %v", err)
	}
	return runtime
}

func workerTestEvent(
	id string,
	eventType string,
	attempts int,
) outbox.StoredEvent {
	return outbox.StoredEvent{
		Event: outbox.Event{
			Type:       eventType,
			Version:    1,
			Source:     "worker-test",
			Subject:    id,
			Payload:    []byte(`{"test":true}`),
			OccurredAt: time.Now().UTC(),
		},
		ID:       id,
		Status:   outbox.StatusPending,
		Attempts: attempts,
	}
}
