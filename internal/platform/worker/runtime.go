package worker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
)

const maxBatchSize = 100

var (
	ErrInvalidConfig        = errors.New("invalid worker configuration")
	ErrHandlerNotRegistered = errors.New("worker handler is not registered")
)

type DeliveryStore interface {
	ClaimBatch(
		context.Context,
		outbox.ClaimRequest,
	) ([]outbox.StoredEvent, error)
	MarkCompleted(
		context.Context,
		string,
		string,
		time.Time,
	) (outbox.DeliveryState, error)
	RecordFailure(
		context.Context,
		outbox.FailureRequest,
	) (outbox.DeliveryState, error)
}

type Config struct {
	WorkerID         string
	BatchSize        int
	PollInterval     time.Duration
	LockTimeout      time.Duration
	HandlerTimeout   time.Duration
	OperationTimeout time.Duration
	MaxAttempts      int
	RetryBaseDelay   time.Duration
	RetryMaxDelay    time.Duration
}

func DefaultConfig(workerID string) Config {
	return Config{
		WorkerID:         workerID,
		BatchSize:        10,
		PollInterval:     time.Second,
		LockTimeout:      30 * time.Second,
		HandlerTimeout:   10 * time.Second,
		OperationTimeout: 5 * time.Second,
		MaxAttempts:      5,
		RetryBaseDelay:   time.Second,
		RetryMaxDelay:    time.Minute,
	}
}

type Runtime struct {
	store    DeliveryStore
	registry *Registry
	logger   *slog.Logger
	config   Config
	now      func() time.Time
}

func NewRuntime(
	store DeliveryStore,
	registry *Registry,
	logger *slog.Logger,
	config Config,
) (*Runtime, error) {
	if store == nil {
		return nil, fmt.Errorf("%w: delivery store is required", ErrInvalidConfig)
	}
	if registry == nil {
		return nil, fmt.Errorf("%w: registry is required", ErrInvalidConfig)
	}
	if logger == nil {
		return nil, fmt.Errorf("%w: logger is required", ErrInvalidConfig)
	}
	if err := validateConfig(config); err != nil {
		return nil, err
	}

	return &Runtime{
		store:    store,
		registry: registry,
		logger:   logger,
		config:   config,
		now:      time.Now,
	}, nil
}

func (r *Runtime) Run(ctx context.Context) error {
	if ctx == nil {
		return errors.New("worker context is required")
	}

	for {
		if err := ctx.Err(); err != nil {
			return nil
		}
		if err := r.poll(ctx); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}

		timer := time.NewTimer(r.config.PollInterval)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				<-timer.C
			}
			return nil
		case <-timer.C:
		}
	}
}

func (r *Runtime) poll(ctx context.Context) error {
	eventTypes := r.registry.EventTypes()
	if len(eventTypes) == 0 {
		return nil
	}

	events, err := r.store.ClaimBatch(ctx, outbox.ClaimRequest{
		WorkerID:    r.config.WorkerID,
		Limit:       r.config.BatchSize,
		Now:         r.now(),
		LockTimeout: r.config.LockTimeout,
		MaxAttempts: r.config.MaxAttempts,
		EventTypes:  eventTypes,
	})
	if err != nil {
		return fmt.Errorf("worker claim batch: %w", err)
	}
	return r.processBatch(ctx, events)
}

func (r *Runtime) processBatch(
	ctx context.Context,
	events []outbox.StoredEvent,
) error {
	if len(events) == 0 {
		return nil
	}

	workCtx := context.WithoutCancel(ctx)
	errorsByEvent := make(chan error, len(events))
	var handlers sync.WaitGroup

	for _, event := range events {
		event := event
		handlers.Add(1)
		go func() {
			defer handlers.Done()
			if err := r.processEvent(workCtx, event); err != nil {
				errorsByEvent <- err
			}
		}()
	}

	handlers.Wait()
	close(errorsByEvent)

	var batchErrors []error
	for err := range errorsByEvent {
		batchErrors = append(batchErrors, err)
	}
	return errors.Join(batchErrors...)
}

func (r *Runtime) processEvent(
	parent context.Context,
	event outbox.StoredEvent,
) error {
	handler, ok := r.registry.Handler(event.Type)
	var handlerErr error

	handlerCtx, cancelHandler := context.WithTimeout(
		parent,
		r.config.HandlerTimeout,
	)
	defer cancelHandler()

	if !ok {
		handlerErr = fmt.Errorf(
			"%w: %s",
			ErrHandlerNotRegistered,
			event.Type,
		)
	} else {
		handlerErr = callHandler(handlerCtx, handler, event)
		if handlerErr == nil && handlerCtx.Err() != nil {
			handlerErr = handlerCtx.Err()
		}
	}

	operationCtx, cancelOperation := context.WithTimeout(
		context.Background(),
		r.config.OperationTimeout,
	)
	defer cancelOperation()

	now := r.now()
	if handlerErr == nil {
		state, err := r.store.MarkCompleted(
			operationCtx,
			event.ID,
			r.config.WorkerID,
			now,
		)
		if err != nil {
			return fmt.Errorf("mark event %s completed: %w", event.ID, err)
		}
		r.logger.Debug(
			"outbox event completed",
			"event_id", event.ID,
			"event_type", event.Type,
			"attempts", state.Attempts,
		)
		return nil
	}

	retryAt := now.Add(r.retryDelay(event.Attempts))
	state, err := r.store.RecordFailure(
		operationCtx,
		outbox.FailureRequest{
			EventID:     event.ID,
			WorkerID:    r.config.WorkerID,
			FailedAt:    now,
			RetryAt:     retryAt,
			MaxAttempts: r.config.MaxAttempts,
		},
	)
	if err != nil {
		return fmt.Errorf("record event %s failure: %w", event.ID, err)
	}

	if state.Status == outbox.StatusFailed {
		r.logger.Error(
			"outbox event failed permanently",
			"event_id", event.ID,
			"event_type", event.Type,
			"attempts", state.Attempts,
			"error", handlerErr,
		)
		return nil
	}

	r.logger.Warn(
		"outbox event scheduled for retry",
		"event_id", event.ID,
		"event_type", event.Type,
		"attempts", state.Attempts,
		"retry_at", state.AvailableAt,
		"error", handlerErr,
	)
	return nil
}

func callHandler(
	ctx context.Context,
	handler Handler,
	event outbox.StoredEvent,
) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf(
				"handler panic: %v\n%s",
				recovered,
				debug.Stack(),
			)
		}
	}()
	return handler.Handle(ctx, event)
}

func (r *Runtime) retryDelay(attempt int) time.Duration {
	delay := r.config.RetryBaseDelay
	for current := 1; current < attempt; current++ {
		if delay >= r.config.RetryMaxDelay ||
			delay > r.config.RetryMaxDelay/2 {
			return r.config.RetryMaxDelay
		}
		delay *= 2
	}
	if delay > r.config.RetryMaxDelay {
		return r.config.RetryMaxDelay
	}
	return delay
}

func validateConfig(config Config) error {
	switch {
	case strings.TrimSpace(config.WorkerID) == "":
		return invalidConfig("worker_id", "is required")
	case config.BatchSize < 1:
		return invalidConfig("batch_size", "must be greater than zero")
	case config.BatchSize > maxBatchSize:
		return invalidConfig(
			"batch_size",
			fmt.Sprintf("must not exceed %d", maxBatchSize),
		)
	case config.PollInterval <= 0:
		return invalidConfig("poll_interval", "must be greater than zero")
	case config.LockTimeout <= 0:
		return invalidConfig("lock_timeout", "must be greater than zero")
	case config.HandlerTimeout <= 0:
		return invalidConfig("handler_timeout", "must be greater than zero")
	case config.HandlerTimeout > config.LockTimeout:
		return invalidConfig(
			"handler_timeout",
			"must not exceed lock_timeout",
		)
	case config.OperationTimeout <= 0:
		return invalidConfig(
			"operation_timeout",
			"must be greater than zero",
		)
	case config.MaxAttempts < 1:
		return invalidConfig("max_attempts", "must be greater than zero")
	case config.RetryBaseDelay <= 0:
		return invalidConfig(
			"retry_base_delay",
			"must be greater than zero",
		)
	case config.RetryMaxDelay < config.RetryBaseDelay:
		return invalidConfig(
			"retry_max_delay",
			"must not be less than retry_base_delay",
		)
	default:
		return nil
	}
}

func invalidConfig(field string, reason string) error {
	return fmt.Errorf("%w: %s %s", ErrInvalidConfig, field, reason)
}
