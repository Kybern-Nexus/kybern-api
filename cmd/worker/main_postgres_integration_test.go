package main

import (
	"context"
	"slices"
	"testing"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/consulting"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/adminnotification"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/notification"
	platformworker "github.com/Kybern-Nexus/kybern-api/internal/platform/worker"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

func TestWorkerHandlersAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	pool := testDatabase.OpenPool(t)
	registry := platformworker.NewRegistry()
	if err := registerHandlers(registry, pool, notificationDependencies{}); err != nil {
		t.Fatalf("registerHandlers() error = %v", err)
	}
	wantWithoutSender := []string{billing.PaymentReceivedEventType}
	for _, eventType := range academy.NotificationEventTypes {
		if eventType != academy.AcademyEnrollmentActivatedEventType {
			wantWithoutSender = append(wantWithoutSender, eventType)
		}
	}
	for _, kind := range adminnotification.EventTypes {
		if !slices.Contains(wantWithoutSender, kind) {
			wantWithoutSender = append(wantWithoutSender, kind)
		}
	}
	slices.Sort(wantWithoutSender)
	if !slices.Equal(registry.EventTypes(), wantWithoutSender) {
		t.Fatalf("registered handlers = %v, want %v", registry.EventTypes(), wantWithoutSender)
	}
	if _, ok := registry.Handler(billing.PaymentReceivedEventType); !ok {
		t.Fatalf("handler %q is not registered", billing.PaymentReceivedEventType)
	}

	registry = platformworker.NewRegistry()
	if err := registerHandlers(registry, pool, notificationDependencies{sender: workerNotificationSender{}}); err != nil {
		t.Fatalf("registerHandlers() with sender error = %v", err)
	}
	wantWithSender := append([]string{academy.AcademyEnrollmentActivatedEventType}, wantWithoutSender...)
	slices.Sort(wantWithSender)
	if !slices.Equal(registry.EventTypes(), wantWithSender) {
		t.Fatalf("registered handlers with sender = %v, want %v", registry.EventTypes(), wantWithSender)
	}
	if _, ok := registry.Handler(academy.AcademyEnrollmentActivatedEventType); !ok {
		t.Fatalf("handler %q is not registered", academy.AcademyEnrollmentActivatedEventType)
	}
	if _, ok := registry.Handler(consulting.LeadCreatedEventType); !ok {
		t.Fatalf("handler %q must deliver in-app without an email destination", consulting.LeadCreatedEventType)
	}

	registry = platformworker.NewRegistry()
	if err := registerHandlers(registry, pool, notificationDependencies{
		sender: workerNotificationSender{}, consultingRecipient: "consulting@example.com",
	}); err != nil {
		t.Fatalf("registerHandlers() with Consulting delivery error = %v", err)
	}
	if _, ok := registry.Handler(consulting.LeadCreatedEventType); !ok {
		t.Fatalf("handler %q is not registered", consulting.LeadCreatedEventType)
	}
}

type workerNotificationSender struct{}

func (workerNotificationSender) Ready(context.Context) error { return nil }

func (workerNotificationSender) Send(context.Context, notification.Message) error { return nil }
