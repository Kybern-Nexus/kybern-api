// Package integration provides isolated PostgreSQL and Redis test harnesses.
package integration

import (
	"os"
	"strings"
	"testing"
)

const (
	// DatabaseURLEnv configures the PostgreSQL service used by the harness.
	DatabaseURLEnv = "TEST_DATABASE_URL"
	// RedisURLEnv configures the Redis service used by the harness.
	RedisURLEnv = "TEST_REDIS_URL"
)

func requireServiceURL(t testing.TB, environmentVariable string) string {
	t.Helper()

	if testing.Short() {
		t.Skip("real infrastructure validation is disabled in short mode")
	}

	value := os.Getenv(environmentVariable)
	if strings.TrimSpace(value) == "" {
		t.Skipf("%s is not set", environmentVariable)
	}
	if value != strings.TrimSpace(value) {
		t.Fatalf("%s must not contain surrounding whitespace", environmentVariable)
	}
	return value
}
