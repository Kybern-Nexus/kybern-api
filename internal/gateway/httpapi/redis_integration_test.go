package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	platformredis "github.com/Kybern-Nexus/kybern-api/internal/platform/redis"
)

const testRedisURLEnv = "TEST_REDIS_URL"

func TestOptionalDependencyHealthAgainstRedis(t *testing.T) {
	if testing.Short() {
		t.Skip("real Redis validation is disabled in short mode")
	}

	redisURL := os.Getenv(testRedisURLEnv)
	if redisURL == "" {
		t.Skipf("%s is not set", testRedisURLEnv)
	}

	healthyRedis, err := platformredis.Open(redisURL)
	if err != nil {
		t.Fatalf("open healthy Redis client: %v", err)
	}
	t.Cleanup(func() {
		if err := healthyRedis.Close(); err != nil {
			t.Errorf("close healthy Redis client: %v", err)
		}
	})

	assertRedisReadiness(
		t,
		healthyRedis,
		http.StatusOK,
		"ready",
		"available",
	)

	unavailableRedis, err := platformredis.Open("redis://127.0.0.1:1/0")
	if err != nil {
		t.Fatalf("open unavailable Redis client: %v", err)
	}
	t.Cleanup(func() {
		if err := unavailableRedis.Close(); err != nil {
			t.Errorf("close unavailable Redis client: %v", err)
		}
	})

	assertRedisReadiness(
		t,
		unavailableRedis,
		http.StatusOK,
		"degraded",
		"unavailable",
	)
}

func assertRedisReadiness(
	t *testing.T,
	redisChecker ReadinessChecker,
	wantHTTPStatus int,
	wantStatus string,
	wantRedisStatus string,
) {
	t.Helper()

	logger := slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil))
	handler := ready(
		logger,
		DependencyCheck{
			Name:     "postgresql",
			Required: true,
			Checker: readinessCheckerFunc(
				func(context.Context) error { return nil },
			),
		},
		DependencyCheck{
			Name:    "redis",
			Checker: redisChecker,
		},
	)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(
		recorder,
		httptest.NewRequest(http.MethodGet, "/readyz", nil),
	)

	if recorder.Code != wantHTTPStatus {
		t.Fatalf(
			"HTTP status = %d, want %d; body = %s",
			recorder.Code,
			wantHTTPStatus,
			recorder.Body.String(),
		)
	}
	var envelope struct {
		Data readinessResponse `json:"data"`
	}
	if err := json.NewDecoder(recorder.Body).Decode(&envelope); err != nil {
		t.Fatalf("decode readiness response: %v", err)
	}
	response := envelope.Data
	if response.Status != wantStatus ||
		response.Dependencies["postgresql"] != "available" ||
		response.Dependencies["redis"] != wantRedisStatus {
		t.Fatalf("readiness response = %+v", response)
	}
}
