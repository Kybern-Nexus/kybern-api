package integration

import (
	"context"
	"testing"
	"time"
)

func TestPostgreSQLHarnessIsolationAgainstPostgreSQL(t *testing.T) {
	first := NewPostgreSQL(t)
	second := NewPostgreSQL(t)
	if first.Name() == second.Name() {
		t.Fatalf("isolated database names are equal: %s", first.Name())
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, database := range []*PostgreSQL{first, second} {
		pool := database.OpenPool(t)
		var currentDatabase string
		if err := pool.QueryRow(ctx, "SELECT current_database()").Scan(
			&currentDatabase,
		); err != nil {
			t.Fatalf("query current isolated database: %v", err)
		}
		if currentDatabase != database.Name() {
			t.Errorf(
				"current database = %q, want %q",
				currentDatabase,
				database.Name(),
			)
		}
	}
}

func TestRedisHarnessIsolationAgainstRedis(t *testing.T) {
	first := NewRedis(t)
	second := NewRedis(t)
	if first.Namespace() == second.Namespace() {
		t.Fatalf("isolated Redis namespaces are equal: %s", first.Namespace())
	}

	const increment = `return {redis.call("INCR", KEYS[1])}`
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, harness := range []*Redis{first, second} {
		result, err := harness.NewClient(t).RunScript(
			ctx,
			increment,
			[]string{"shared-key"},
		)
		if err != nil {
			t.Fatalf("increment isolated Redis key: %v", err)
		}
		if len(result) != 1 || result[0] != int64(1) {
			t.Errorf("isolated Redis result = %v, want [1]", result)
		}
	}
}
