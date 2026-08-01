package academy

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"
)

const maxApplicationDraftCleanupBatchSize = 100

var ErrApplicationDraftRetentionUnavailable = errors.New("academy application draft retention is unavailable")

type ApplicationDraftRetentionStore interface {
	AbandonStaleApplicationDrafts(context.Context, time.Time, time.Time, int) (int, error)
	PurgeAbandonedApplications(context.Context, time.Time, time.Time, int) (int, error)
}

type ApplicationDraftRetentionConfig struct {
	InactiveAfter    time.Duration
	PurgeAfter       time.Duration
	PollInterval     time.Duration
	OperationTimeout time.Duration
	BatchSize        int
}

func DefaultApplicationDraftRetentionConfig() ApplicationDraftRetentionConfig {
	return ApplicationDraftRetentionConfig{
		InactiveAfter:    30 * 24 * time.Hour,
		PurgeAfter:       30 * 24 * time.Hour,
		PollInterval:     time.Hour,
		OperationTimeout: 30 * time.Second,
		BatchSize:        100,
	}
}

type ApplicationDraftRetentionResult struct {
	Abandoned int
	Purged    int
}

type ApplicationDraftRetentionRuntime struct {
	store  ApplicationDraftRetentionStore
	logger *slog.Logger
	config ApplicationDraftRetentionConfig
	now    func() time.Time
}

func NewApplicationDraftRetentionRuntime(
	store ApplicationDraftRetentionStore,
	logger *slog.Logger,
	config ApplicationDraftRetentionConfig,
) (*ApplicationDraftRetentionRuntime, error) {
	if store == nil {
		return nil, fmt.Errorf("%w: store is required", ErrApplicationDraftRetentionUnavailable)
	}
	if logger == nil {
		return nil, fmt.Errorf("%w: logger is required", ErrApplicationDraftRetentionUnavailable)
	}
	if err := validateApplicationDraftRetentionConfig(config); err != nil {
		return nil, err
	}
	return &ApplicationDraftRetentionRuntime{store: store, logger: logger, config: config, now: time.Now}, nil
}

func (runtime *ApplicationDraftRetentionRuntime) Run(ctx context.Context) error {
	if ctx == nil {
		return fmt.Errorf("%w: context is required", ErrApplicationDraftRetentionUnavailable)
	}
	for {
		if ctx.Err() != nil {
			return nil
		}
		operationCtx, cancel := context.WithTimeout(ctx, runtime.config.OperationTimeout)
		result, err := runtime.RunOnce(operationCtx)
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			runtime.logger.Error("application draft retention failed", "error", err)
		} else if result.Abandoned > 0 || result.Purged > 0 {
			runtime.logger.Info(
				"application draft retention completed",
				"abandoned", result.Abandoned,
				"purged", result.Purged,
			)
		}

		timer := time.NewTimer(runtime.config.PollInterval)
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

func (runtime *ApplicationDraftRetentionRuntime) RunOnce(
	ctx context.Context,
) (ApplicationDraftRetentionResult, error) {
	if runtime == nil || runtime.store == nil || runtime.now == nil {
		return ApplicationDraftRetentionResult{}, ErrApplicationDraftRetentionUnavailable
	}
	if ctx == nil {
		return ApplicationDraftRetentionResult{}, fmt.Errorf("%w: context is required", ErrApplicationDraftRetentionUnavailable)
	}
	now := runtime.now().UTC()
	if now.IsZero() {
		return ApplicationDraftRetentionResult{}, fmt.Errorf("%w: clock returned zero time", ErrApplicationDraftRetentionUnavailable)
	}
	result := ApplicationDraftRetentionResult{}
	for {
		count, err := runtime.store.AbandonStaleApplicationDrafts(
			ctx, now.Add(-runtime.config.InactiveAfter), now, runtime.config.BatchSize,
		)
		if err != nil {
			return ApplicationDraftRetentionResult{}, fmt.Errorf("abandon stale application drafts: %w", err)
		}
		result.Abandoned += count
		if count < runtime.config.BatchSize {
			break
		}
	}
	for {
		count, err := runtime.store.PurgeAbandonedApplications(
			ctx, now.Add(-runtime.config.PurgeAfter), now, runtime.config.BatchSize,
		)
		if err != nil {
			return ApplicationDraftRetentionResult{}, fmt.Errorf("purge abandoned applications: %w", err)
		}
		result.Purged += count
		if count < runtime.config.BatchSize {
			break
		}
	}
	return result, nil
}

func validateApplicationDraftRetentionConfig(config ApplicationDraftRetentionConfig) error {
	switch {
	case config.InactiveAfter <= 0:
		return invalidField("inactive_after", "must be greater than zero")
	case config.PurgeAfter <= 0:
		return invalidField("purge_after", "must be greater than zero")
	case config.PollInterval <= 0:
		return invalidField("poll_interval", "must be greater than zero")
	case config.OperationTimeout <= 0:
		return invalidField("operation_timeout", "must be greater than zero")
	case config.BatchSize < 1 || config.BatchSize > maxApplicationDraftCleanupBatchSize:
		return invalidField("batch_size", "must be between 1 and 100")
	default:
		return nil
	}
}
