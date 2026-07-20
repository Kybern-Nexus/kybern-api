// Package redis provides the shared Redis infrastructure adapter.
//
// Redis is optional infrastructure. Constructing a client validates
// configuration but does not require the server to be reachable; callers use
// Check to observe availability without making process startup depend on it.
package redis

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	goredis "github.com/redis/go-redis/v9"
)

const (
	defaultDialTimeout  = 500 * time.Millisecond
	defaultReadTimeout  = 500 * time.Millisecond
	defaultWriteTimeout = 500 * time.Millisecond
	defaultPoolTimeout  = 500 * time.Millisecond
	defaultMaxRetries   = 1
	defaultDialRetries  = 1
)

var (
	ErrInvalidURL        = errors.New("invalid Redis URL")
	ErrClientUnavailable = errors.New("Redis client is unavailable")
)

type Client struct {
	client *goredis.Client
}

func UseLogger(logger *slog.Logger) {
	if logger != nil {
		goredis.SetLogger(slogAdapter{logger: logger})
	}
}

func Open(redisURL string) (*Client, error) {
	if strings.TrimSpace(redisURL) == "" {
		return nil, fmt.Errorf("%w: REDIS_URL is required", ErrInvalidURL)
	}
	if redisURL != strings.TrimSpace(redisURL) {
		return nil, fmt.Errorf(
			"%w: REDIS_URL must not contain surrounding whitespace",
			ErrInvalidURL,
		)
	}

	options, err := goredis.ParseURL(redisURL)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidURL, err)
	}
	options.DialTimeout = defaultDialTimeout
	options.ReadTimeout = defaultReadTimeout
	options.WriteTimeout = defaultWriteTimeout
	options.PoolTimeout = defaultPoolTimeout
	options.MaxRetries = defaultMaxRetries
	options.DialerRetries = defaultDialRetries

	return &Client{client: goredis.NewClient(options)}, nil
}

func (client *Client) Check(ctx context.Context) error {
	if ctx == nil {
		return errors.New("Redis check context is required")
	}
	if client == nil || client.client == nil {
		return ErrClientUnavailable
	}
	if err := client.client.Ping(ctx).Err(); err != nil {
		return fmt.Errorf("Redis readiness: %w", err)
	}
	return nil
}

func (client *Client) RunScript(
	ctx context.Context,
	script string,
	keys []string,
	arguments ...any,
) ([]any, error) {
	if ctx == nil {
		return nil, errors.New("Redis script context is required")
	}
	if client == nil || client.client == nil {
		return nil, ErrClientUnavailable
	}
	if strings.TrimSpace(script) == "" {
		return nil, errors.New("Redis script is required")
	}

	result, err := goredis.NewScript(script).
		Run(ctx, client.client, keys, arguments...).
		Slice()
	if err != nil {
		return nil, fmt.Errorf("run Redis script: %w", err)
	}
	return result, nil
}

type slogAdapter struct {
	logger *slog.Logger
}

func (adapter slogAdapter) Printf(
	ctx context.Context,
	format string,
	arguments ...any,
) {
	adapter.logger.WarnContext(
		ctx,
		"Redis client warning",
		"detail", fmt.Sprintf(format, arguments...),
	)
}

func (client *Client) Close() error {
	if client == nil || client.client == nil {
		return ErrClientUnavailable
	}
	if err := client.client.Close(); err != nil {
		return fmt.Errorf("close Redis client: %w", err)
	}
	return nil
}
