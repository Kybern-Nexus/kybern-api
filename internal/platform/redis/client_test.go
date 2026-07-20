package redis

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestOpenValidatesRedisURLWithoutConnecting(t *testing.T) {
	t.Parallel()

	client, err := Open("redis://127.0.0.1:1/0")
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Errorf("Close() error = %v", err)
		}
	})

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := client.Check(ctx); err == nil {
		t.Fatal("Check() error = nil for unavailable Redis")
	}
}

func TestOpenRejectsInvalidRedisURL(t *testing.T) {
	t.Parallel()

	for _, redisURL := range []string{
		"",
		" ",
		" redis://localhost:6379",
		"http://localhost:6379",
		"://missing",
	} {
		if _, err := Open(redisURL); !errors.Is(err, ErrInvalidURL) {
			t.Errorf("Open(%q) error = %v, want ErrInvalidURL", redisURL, err)
		}
	}
}

func TestClientRejectsUnavailableState(t *testing.T) {
	t.Parallel()

	var client *Client
	if err := client.Check(context.Background()); !errors.Is(
		err,
		ErrClientUnavailable,
	) {
		t.Errorf("nil client Check() error = %v", err)
	}
	if err := client.Close(); !errors.Is(err, ErrClientUnavailable) {
		t.Errorf("nil client Close() error = %v", err)
	}

	client, err := Open("redis://localhost:6379")
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	if err := client.Check(nil); err == nil {
		t.Fatal("Check(nil) error = nil")
	}
	if _, err := client.RunScript(nil, "return {1}", nil); err == nil {
		t.Fatal("RunScript(nil) error = nil")
	}
	if _, err := client.RunScript(
		context.Background(),
		" ",
		nil,
	); err == nil {
		t.Fatal("RunScript(blank) error = nil")
	}
	if err := client.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if err := client.Check(context.Background()); err == nil {
		t.Fatal("Check() error = nil after close")
	}
	if _, err := client.RunScript(
		context.Background(),
		"return {1}",
		nil,
	); err == nil {
		t.Fatal("RunScript() error = nil after close")
	}
}

func TestSlogAdapterEmitsStructuredMessage(t *testing.T) {
	t.Parallel()

	var output bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&output, nil))
	slogAdapter{logger: logger}.Printf(
		context.Background(),
		"dial failed: %s",
		"connection refused",
	)

	if logLine := output.String(); !strings.Contains(
		logLine,
		`"msg":"Redis client warning"`,
	) || !strings.Contains(logLine, "dial failed: connection refused") {
		t.Fatalf("log line = %q", logLine)
	}
}
