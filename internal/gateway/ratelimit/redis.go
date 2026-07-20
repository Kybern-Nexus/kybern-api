package ratelimit

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

const fixedWindowScript = `
local count = redis.call("INCR", KEYS[1])
if count == 1 then
	redis.call("PEXPIRE", KEYS[1], ARGV[1])
end
local ttl = redis.call("PTTL", KEYS[1])
if ttl < 0 then
	redis.call("PEXPIRE", KEYS[1], ARGV[1])
	ttl = tonumber(ARGV[1])
end
return {count, ttl}
`

type ScriptRunner interface {
	RunScript(
		ctx context.Context,
		script string,
		keys []string,
		arguments ...any,
	) ([]any, error)
}

type RedisLimiter struct {
	runner ScriptRunner
	now    func() time.Time
}

func NewRedisLimiter(runner ScriptRunner) *RedisLimiter {
	return &RedisLimiter{
		runner: runner,
		now:    time.Now,
	}
}

func (limiter *RedisLimiter) Allow(
	ctx context.Context,
	key string,
	policy Policy,
) (Decision, error) {
	if ctx == nil {
		return Decision{}, errors.New("rate limit context is required")
	}
	if limiter == nil || limiter.runner == nil {
		return Decision{}, ErrLimiterUnavailable
	}
	if err := validatePolicy(policy); err != nil {
		return Decision{}, err
	}
	if strings.TrimSpace(key) == "" {
		return Decision{}, fmt.Errorf("%w: key is required", ErrInvalidKey)
	}

	result, err := limiter.runner.RunScript(
		ctx,
		fixedWindowScript,
		[]string{redisKey(policy.Name, key)},
		policy.Window.Milliseconds(),
	)
	if err != nil {
		return Decision{}, fmt.Errorf("run Redis rate limit script: %w", err)
	}
	if len(result) != 2 {
		return Decision{}, fmt.Errorf(
			"decode Redis rate limit result: got %d values",
			len(result),
		)
	}

	count, ok := result[0].(int64)
	if !ok {
		return Decision{}, fmt.Errorf(
			"decode Redis rate limit count: got %T",
			result[0],
		)
	}
	ttlMilliseconds, ok := result[1].(int64)
	if !ok {
		return Decision{}, fmt.Errorf(
			"decode Redis rate limit TTL: got %T",
			result[1],
		)
	}
	if count < 1 || ttlMilliseconds < 0 {
		return Decision{}, errors.New("decode Redis rate limit result: invalid values")
	}

	remaining := int64(policy.Limit) - count
	if remaining < 0 {
		remaining = 0
	}

	return Decision{
		Allowed:   count <= int64(policy.Limit),
		Limit:     policy.Limit,
		Remaining: int(remaining),
		ResetAt: limiter.now().Add(
			time.Duration(ttlMilliseconds) * time.Millisecond,
		),
	}, nil
}

func validatePolicy(policy Policy) error {
	if strings.TrimSpace(policy.Name) == "" ||
		policy.Name != strings.TrimSpace(policy.Name) {
		return fmt.Errorf("%w: name is required", ErrInvalidPolicy)
	}
	if policy.Limit < 1 {
		return fmt.Errorf("%w: limit must be greater than zero", ErrInvalidPolicy)
	}
	if policy.Window < time.Millisecond {
		return fmt.Errorf(
			"%w: window must be at least one millisecond",
			ErrInvalidPolicy,
		)
	}
	if policy.FailureMode != FailOpen && policy.FailureMode != FailClosed {
		return fmt.Errorf("%w: failure mode must be open or closed", ErrInvalidPolicy)
	}
	return nil
}

func redisKey(policyName string, key string) string {
	hash := sha256.Sum256([]byte(policyName + "\x00" + key))
	return "kybern:gateway:rate_limit:" + hex.EncodeToString(hash[:])
}
