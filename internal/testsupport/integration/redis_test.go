package integration

import (
	"context"
	"slices"
	"testing"
)

func TestRedisClientPrefixesKeysWithoutMutatingInput(t *testing.T) {
	original := []string{"one", "two"}
	adapter := &recordingRedisAdapter{}
	client := &RedisClient{client: adapter, namespace: "test:"}

	if _, err := client.RunScript(t.Context(), "return {}", original); err != nil {
		t.Fatalf("run script: %v", err)
	}
	if original[0] != "one" || original[1] != "two" {
		t.Fatalf("input keys were mutated: %v", original)
	}
	if !slices.Equal(adapter.keys, []string{"test:one", "test:two"}) {
		t.Fatalf("delegated keys = %v", adapter.keys)
	}
}

type recordingRedisAdapter struct {
	keys []string
}

func (adapter *recordingRedisAdapter) Check(context.Context) error {
	return nil
}

func (adapter *recordingRedisAdapter) RunScript(
	_ context.Context,
	_ string,
	keys []string,
	_ ...any,
) ([]any, error) {
	adapter.keys = append([]string(nil), keys...)
	return []any{}, nil
}

func (adapter *recordingRedisAdapter) Close() error {
	return nil
}
