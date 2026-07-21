package ratelimit_test

import (
	"context"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/gateway/ratelimit"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
)

func TestDistributedLimitAcrossInstancesAgainstRedis(t *testing.T) {
	redis := integration.NewRedis(t)
	firstClient := redis.NewClient(t)
	secondClient := redis.NewClient(t)
	firstLimiter := ratelimit.NewRedisLimiter(firstClient)
	secondLimiter := ratelimit.NewRedisLimiter(secondClient)
	policy := ratelimit.Policy{
		Name:        "integration",
		Limit:       2,
		Window:      30 * time.Second,
		FailureMode: ratelimit.FailClosed,
	}
	key := "client"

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
