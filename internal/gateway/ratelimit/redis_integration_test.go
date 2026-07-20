package ratelimit_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/gateway/ratelimit"
	platformredis "github.com/Kybern-Nexus/kybern-api/internal/platform/redis"
)

const testRedisURLEnv = "TEST_REDIS_URL"

func TestDistributedLimitAcrossInstancesAgainstRedis(t *testing.T) {
	if testing.Short() {
		t.Skip("real Redis validation is disabled in short mode")
	}

	redisURL := os.Getenv(testRedisURLEnv)
	if redisURL == "" {
		t.Skipf("%s is not set", testRedisURLEnv)
	}

	firstClient := openRedis(t, redisURL)
	secondClient := openRedis(t, redisURL)
	firstLimiter := ratelimit.NewRedisLimiter(firstClient)
	secondLimiter := ratelimit.NewRedisLimiter(secondClient)
	policy := ratelimit.Policy{
		Name:        fmt.Sprintf("integration-%d", time.Now().UnixNano()),
		Limit:       2,
		Window:      30 * time.Second,
		FailureMode: ratelimit.FailClosed,
	}
	key := fmt.Sprintf("client-%d", time.Now().UnixNano())

	first, err := firstLimiter.Allow(context.Background(), key, policy)
	if err != nil {
		t.Fatalf("first instance Allow(): %v", err)
	}
	second, err := secondLimiter.Allow(context.Background(), key, policy)
	if err != nil {
		t.Fatalf("second instance Allow(): %v", err)
	}
	third, err := firstLimiter.Allow(context.Background(), key, policy)
	if err != nil {
		t.Fatalf("shared limit Allow(): %v", err)
	}

	if !first.Allowed || first.Remaining != 1 {
		t.Fatalf("first decision = %+v", first)
	}
	if !second.Allowed || second.Remaining != 0 {
		t.Fatalf("second decision = %+v", second)
	}
	if third.Allowed || third.Remaining != 0 {
		t.Fatalf("third decision = %+v, want distributed denial", third)
	}
}

func openRedis(t *testing.T, redisURL string) *platformredis.Client {
	t.Helper()

	client, err := platformredis.Open(redisURL)
	if err != nil {
		t.Fatalf("open Redis client: %v", err)
	}
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Errorf("close Redis client: %v", err)
		}
	})
	return client
}
