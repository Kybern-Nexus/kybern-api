package main

import (
	"context"
	"testing"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/notification"
	platformworker "github.com/Kybern-Nexus/kybern-api/internal/platform/worker"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

func TestWorkerHandlersAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	pool := testDatabase.OpenPool(t)
	registry := platformworker.NewRegistry()
	if err := registerHandlers(registry, pool, nil); err != nil {
		t.Fatalf("registerHandlers() error = %v", err)
	}
	if registry.Len() != 1 {
		t.Fatalf("registered handlers = %d, want 1", registry.Len())
	}
	if _, ok := registry.Handler(billing.PaymentReceivedEventType); !ok {
		t.Fatalf("handler %q is not registered", billing.PaymentReceivedEventType)
	}

	registry = platformworker.NewRegistry()
	if err := registerHandlers(registry, pool, workerNotificationSender{}); err != nil {
		t.Fatalf("registerHandlers() with sender error = %v", err)
	}
	if registry.Len() != 2 {
		t.Fatalf("registered handlers with sender = %d, want 2", registry.Len())
	}
	if _, ok := registry.Handler(academy.AcademyEnrollmentActivatedEventType); !ok {
		t.Fatalf("handler %q is not registered", academy.AcademyEnrollmentActivatedEventType)
	}
}

type workerNotificationSender struct{}

func (workerNotificationSender) Ready(context.Context) error { return nil }

func (workerNotificationSender) Send(context.Context, notification.Message) error { return nil }
