package database

import (
	"context"
	"strings"
	"testing"
)

func TestOpenRequiresDatabaseURL(t *testing.T) {
	_, err := Open(context.Background(), "")
	if err == nil {
		t.Fatal("Open() error = nil, want an error")
	}
	if !strings.Contains(err.Error(), "DATABASE_URL is required") {
		t.Errorf("Open() error = %q, want missing URL error", err)
	}
}
