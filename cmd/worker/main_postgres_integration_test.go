package main

import (
	"testing"

	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	platformworker "github.com/Kybern-Nexus/kybern-api/internal/platform/worker"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

func TestWorkerHandlersAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	pool := testDatabase.OpenPool(t)
	registry := platformworker.NewRegistry()
	if err := registerHandlers(registry, pool); err != nil {
		t.Fatalf("registerHandlers() error = %v", err)
	}
	if registry.Len() != 1 {
		t.Fatalf("registered handlers = %d, want 1", registry.Len())
	}
	if _, ok := registry.Handler(billing.PaymentReceivedEventType); !ok {
		t.Fatalf("handler %q is not registered", billing.PaymentReceivedEventType)
	}
}
