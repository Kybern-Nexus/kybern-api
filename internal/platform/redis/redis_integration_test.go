package redis_test

import (
	"context"
	"os"
	"testing"
	"time"

	platformredis "github.com/Kybern-Nexus/kybern-api/internal/platform/redis"
)

const testRedisURLEnv = "TEST_REDIS_URL"

func TestClientHealthAgainstRedis(t *testing.T) {
	if testing.Short() {
		t.Skip("real Redis validation is disabled in short mode")
	}

	redisURL := os.Getenv(testRedisURLEnv)
	if redisURL == "" {
		t.Skipf("%s is not set", testRedisURLEnv)
	}

	client, err := platformredis.Open(redisURL)
	if err != nil {
		t.Fatalf("open Redis client: %v", err)
	}
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Errorf("close Redis client: %v", err)
		}
	})

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := client.Check(ctx); err != nil {
		t.Fatalf("check Redis health: %v", err)
	}
}
