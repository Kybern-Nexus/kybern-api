package ratelimit

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

type scriptRunnerFunc func(
	ctx context.Context,
	script string,
	keys []string,
	arguments ...any,
) ([]any, error)

func (fn scriptRunnerFunc) RunScript(
	ctx context.Context,
	script string,
	keys []string,
	arguments ...any,
) ([]any, error) {
	return fn(ctx, script, keys, arguments...)
}

func TestRedisLimiterReturnsFixedWindowDecision(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, time.July, 20, 12, 0, 0, 0, time.UTC)
	var gotScript string
	var gotKeys []string
	var gotArguments []any
	limiter := NewRedisLimiter(scriptRunnerFunc(func(
		_ context.Context,
		script string,
		keys []string,
		arguments ...any,
	) ([]any, error) {
		gotScript = script
		gotKeys = keys
		gotArguments = arguments
		return []any{int64(2), int64(15_000)}, nil
	}))
	limiter.now = func() time.Time { return now }

	decision, err := limiter.Allow(
		context.Background(),
		"203.0.113.10",
		Policy{
			Name:        "public",
			Limit:       3,
			Window:      30 * time.Second,
			FailureMode: FailOpen,
		},
	)
	if err != nil {
		t.Fatalf("Allow() error = %v", err)
	}
	if !decision.Allowed ||
		decision.Limit != 3 ||
		decision.Remaining != 1 ||
		!decision.ResetAt.Equal(now.Add(15*time.Second)) {
		t.Fatalf("decision = %+v", decision)
	}
	if !strings.Contains(gotScript, `redis.call("INCR", KEYS[1])`) {
		t.Errorf("script does not contain atomic increment")
	}
	if len(gotKeys) != 1 ||
		strings.Contains(gotKeys[0], "203.0.113.10") ||
		!strings.HasPrefix(gotKeys[0], "kybern:gateway:rate_limit:") {
		t.Errorf("Redis keys = %v", gotKeys)
	}
	if len(gotArguments) != 1 || gotArguments[0] != int64(30_000) {
		t.Errorf("script arguments = %v, want [30000]", gotArguments)
	}
}

func TestRedisLimiterDeniesExhaustedWindow(t *testing.T) {
	t.Parallel()

	limiter := NewRedisLimiter(scriptRunnerFunc(func(
		context.Context,
		string,
		[]string,
		...any,
	) ([]any, error) {
		return []any{int64(4), int64(10_000)}, nil
	}))

	decision, err := limiter.Allow(
		context.Background(),
		"client",
		Policy{
			Name:        "public",
			Limit:       3,
			Window:      time.Minute,
			FailureMode: FailClosed,
		},
	)
	if err != nil {
		t.Fatalf("Allow() error = %v", err)
	}
	if decision.Allowed || decision.Remaining != 0 {
		t.Fatalf("decision = %+v, want denied with no remaining quota", decision)
	}
}

func TestRedisLimiterValidatesInput(t *testing.T) {
	t.Parallel()

	validPolicy := Policy{
		Name:        "public",
		Limit:       1,
		Window:      time.Second,
		FailureMode: FailOpen,
	}
	runner := scriptRunnerFunc(func(
		context.Context,
		string,
		[]string,
		...any,
	) ([]any, error) {
		return []any{int64(1), int64(1_000)}, nil
	})

	var nilLimiter *RedisLimiter
	if _, err := nilLimiter.Allow(
		context.Background(),
		"client",
		validPolicy,
	); !errors.Is(err, ErrLimiterUnavailable) {
		t.Errorf("nil limiter error = %v", err)
	}

	tests := []struct {
		name    string
		ctx     context.Context
		key     string
		policy  Policy
		wantErr error
	}{
		{
			name:    "nil context",
			key:     "client",
			policy:  validPolicy,
			wantErr: errors.New("context"),
		},
		{
			name:    "blank key",
			ctx:     context.Background(),
			key:     " ",
			policy:  validPolicy,
			wantErr: ErrInvalidKey,
		},
		{
			name:    "blank policy name",
			ctx:     context.Background(),
			key:     "client",
			policy:  Policy{Limit: 1, Window: time.Second, FailureMode: FailOpen},
			wantErr: ErrInvalidPolicy,
		},
		{
			name:    "zero limit",
			ctx:     context.Background(),
			key:     "client",
			policy:  Policy{Name: "public", Window: time.Second, FailureMode: FailOpen},
			wantErr: ErrInvalidPolicy,
		},
		{
			name:    "sub-millisecond window",
			ctx:     context.Background(),
			key:     "client",
			policy:  Policy{Name: "public", Limit: 1, Window: time.Nanosecond, FailureMode: FailOpen},
			wantErr: ErrInvalidPolicy,
		},
		{
			name:    "unknown failure mode",
			ctx:     context.Background(),
			key:     "client",
			policy:  Policy{Name: "public", Limit: 1, Window: time.Second},
			wantErr: ErrInvalidPolicy,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			limiter := NewRedisLimiter(runner)
			_, err := limiter.Allow(tt.ctx, tt.key, tt.policy)
			if tt.ctx == nil {
				if err == nil || !strings.Contains(err.Error(), "context") {
					t.Fatalf("Allow() error = %v, want context error", err)
				}
				return
			}
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("Allow() error = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

func TestRedisLimiterPropagatesScriptAndDecodeErrors(t *testing.T) {
	t.Parallel()

	policy := Policy{
		Name:        "public",
		Limit:       1,
		Window:      time.Second,
		FailureMode: FailOpen,
	}
	scriptErr := errors.New("Redis unavailable")
	limiter := NewRedisLimiter(scriptRunnerFunc(func(
		context.Context,
		string,
		[]string,
		...any,
	) ([]any, error) {
		return nil, scriptErr
	}))
	if _, err := limiter.Allow(
		context.Background(),
		"client",
		policy,
	); !errors.Is(err, scriptErr) {
		t.Fatalf("Allow() error = %v, want script error", err)
	}

	limiter = NewRedisLimiter(scriptRunnerFunc(func(
		context.Context,
		string,
		[]string,
		...any,
	) ([]any, error) {
		return []any{"one", int64(1_000)}, nil
	}))
	if _, err := limiter.Allow(
		context.Background(),
		"client",
		policy,
	); err == nil {
		t.Fatal("Allow() decode error = nil")
	}
}
