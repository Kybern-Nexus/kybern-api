package redis_test

import (
	"context"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
)

func TestClientHealthAgainstRedis(t *testing.T) {
	redis := integration.NewRedis(t)
	client := redis.NewClient(t)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := client.Check(ctx); err != nil {
		t.Fatalf("check Redis health: %v", err)
	}
}
