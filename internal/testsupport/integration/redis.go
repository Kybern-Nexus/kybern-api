package integration

import (
	"context"
	"testing"

	platformredis "github.com/Kybern-Nexus/kybern-api/internal/platform/redis"
	goredis "github.com/redis/go-redis/v9"
)

// Redis owns a unique key namespace in the configured Redis test service.
type Redis struct {
	redisURL  string
	namespace string
	admin     *goredis.Client
}

// RedisClient delegates health checks and prefixes every script key.
type RedisClient struct {
	client    redisAdapter
	namespace string
}

type redisAdapter interface {
	Check(ctx context.Context) error
	RunScript(
		ctx context.Context,
		script string,
		keys []string,
		arguments ...any,
	) ([]any, error)
	Close() error
}

// NewRedis allocates a unique namespace and registers automatic cleanup.
func NewRedis(t testing.TB) *Redis {
	t.Helper()

	redisURL := requireServiceURL(t, RedisURLEnv)
	options, err := goredis.ParseURL(redisURL)
	if err != nil {
		t.Fatalf("parse %s: %v", RedisURLEnv, err)
	}
	admin := goredis.NewClient(options)
	t.Cleanup(func() {
		if err := admin.Close(); err != nil {
			t.Errorf("close Redis harness admin client: %v", err)
		}
	})

	ctx, cancel := context.WithTimeout(
		context.Background(),
		infrastructureOperationTimeout,
	)
	defer cancel()
	if err := admin.Ping(ctx).Err(); err != nil {
		t.Fatalf("connect to Redis test service: %v", err)
	}

	harness := &Redis{
		redisURL:  redisURL,
		namespace: "kybern:test:" + uniqueIdentifier() + ":",
		admin:     admin,
	}
	t.Cleanup(func() {
		harness.cleanup(t)
	})
	t.Logf("Redis integration namespace: %s", harness.namespace)
	return harness
}

// Namespace returns the unique prefix used for diagnostics and cleanup.
func (redis *Redis) Namespace() string {
	if redis == nil {
		return ""
	}
	return redis.namespace
}

// NewClient opens an independently pooled client scoped to the namespace.
func (redis *Redis) NewClient(t testing.TB) *RedisClient {
	t.Helper()

	client, err := platformredis.Open(redis.redisURL)
	if err != nil {
		t.Fatalf("open namespaced Redis client: %v", err)
	}
	wrapped := &RedisClient{
		client:    client,
		namespace: redis.namespace,
	}
	t.Cleanup(func() {
		if err := wrapped.Close(); err != nil {
			t.Errorf("close namespaced Redis client: %v", err)
		}
	})
	return wrapped
}

// Check reports whether the configured Redis service is reachable.
func (client *RedisClient) Check(ctx context.Context) error {
	return client.client.Check(ctx)
}

// RunScript prefixes every key before delegating to the production adapter.
func (client *RedisClient) RunScript(
	ctx context.Context,
	script string,
	keys []string,
	arguments ...any,
) ([]any, error) {
	namespacedKeys := make([]string, len(keys))
	for index, key := range keys {
		namespacedKeys[index] = client.namespace + key
	}
	return client.client.RunScript(
		ctx,
		script,
		namespacedKeys,
		arguments...,
	)
}

// Close closes the underlying production Redis client.
func (client *RedisClient) Close() error {
	return client.client.Close()
}

func (redis *Redis) cleanup(t testing.TB) {
	t.Helper()

	ctx, cancel := context.WithTimeout(
		context.Background(),
		infrastructureOperationTimeout,
	)
	defer cancel()

	var cursor uint64
	for {
		keys, nextCursor, err := redis.admin.Scan(
			ctx,
			cursor,
			redis.namespace+"*",
			100,
		).Result()
		if err != nil {
			t.Errorf("scan Redis integration namespace: %v", err)
			return
		}
		if len(keys) > 0 {
			if err := redis.admin.Del(ctx, keys...).Err(); err != nil {
				t.Errorf("clean Redis integration namespace: %v", err)
				return
			}
		}
		cursor = nextCursor
		if cursor == 0 {
			return
		}
	}
}
