package httpapi

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/consulting"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/consultingnotification"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/notification"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
	platformworker "github.com/Kybern-Nexus/kybern-api/internal/platform/worker"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

func TestConsultingNotificationHTTPWorkerAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	db := testDatabase.OpenPool(t)
	leads, err := consulting.NewPostgreSQLLeadService(db)
	if err != nil {
		t.Fatal(err)
	}
	api, err := NewConsultingAPI(slog.New(slog.NewTextHandler(io.Discard, nil)), leads)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	if err := api.Register(mux); err != nil {
		t.Fatal(err)
	}
	body := `{"firstName":"Grace","lastName":"Hopper","email":"Grace@Example.com","company":"Compiler Labs","role":"CTO","message":"We need a secure platform assessment and delivery roadmap."}`
	response := serveConsultingRequest(mux, http.MethodPost, body, consultingHTTPKey(0x67))
	if response.Code != http.StatusCreated || strings.Contains(response.Body.String(), "Grace@Example.com") {
		t.Fatalf("lead submission = %d %s", response.Code, response.Body.String())
	}

	var eventID string
	if err := db.QueryRow(context.Background(), `SELECT id::text FROM shared.outbox_events WHERE event_type=$1`, consulting.LeadCreatedEventType).Scan(&eventID); err != nil {
		t.Fatalf("read lead-created event: %v", err)
	}
	sender := &ambiguousConsultingSender{delivered: make(map[string]notification.Message)}
	handler, err := consultingnotification.NewPostgreSQLHandler(db, sender, "consulting@example.com")
	if err != nil {
		t.Fatal(err)
	}
	registry := platformworker.NewRegistry()
	if err := registry.Register(consulting.LeadCreatedEventType, handler); err != nil {
		t.Fatal(err)
	}
	config := platformworker.DefaultConfig("consulting-notification-test")
	config.BatchSize = 1
	config.PollInterval = 5 * time.Millisecond
	config.RetryBaseDelay = 5 * time.Millisecond
	config.RetryMaxDelay = 10 * time.Millisecond
	config.HandlerTimeout = time.Second
	config.OperationTimeout = time.Second
	runtime, err := platformworker.NewRuntime(
		outbox.NewDeliveryRepository(db), registry,
		slog.New(slog.NewTextHandler(io.Discard, nil)), config,
	)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runtime.Run(ctx) }()

	deadline := time.Now().Add(5 * time.Second)
	var status string
	var attempts int
	var processed bool
	for time.Now().Before(deadline) {
		err = db.QueryRow(context.Background(), `SELECT status,attempts,processed_at IS NOT NULL FROM shared.outbox_events WHERE id=$1::uuid`, eventID).Scan(&status, &attempts, &processed)
		if err == nil && status == "completed" && processed {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	if runErr := <-done; runErr != nil {
		t.Fatalf("worker runtime error = %v", runErr)
	}
	if err != nil || status != "completed" || !processed || attempts != 2 {
		t.Fatalf("event state = status:%q attempts:%d processed:%t error:%v", status, attempts, processed, err)
	}

	sender.mu.Lock()
	defer sender.mu.Unlock()
	if sender.calls != 2 || len(sender.delivered) != 1 {
		t.Fatalf("provider calls/logical deliveries = %d/%d", sender.calls, len(sender.delivered))
	}
	for _, message := range sender.delivered {
		if message.CorrelationID != eventID || message.Template != consultingnotification.LeadReceivedTemplate ||
			message.Recipient != "consulting@example.com" || message.Parameters["contact_email"] != "Grace@Example.com" {
			t.Fatalf("delivered message = %+v", message)
		}
	}
}

type ambiguousConsultingSender struct {
	mu        sync.Mutex
	calls     int
	delivered map[string]notification.Message
}

func (*ambiguousConsultingSender) Ready(context.Context) error { return nil }

func (sender *ambiguousConsultingSender) Send(_ context.Context, message notification.Message) error {
	sender.mu.Lock()
	defer sender.mu.Unlock()
	sender.calls++
	if _, exists := sender.delivered[message.IdempotencyKey]; exists {
		return nil
	}
	sender.delivered[message.IdempotencyKey] = message
	return errors.New("ambiguous provider response after acceptance")
}
