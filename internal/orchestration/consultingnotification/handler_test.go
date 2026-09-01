package consultingnotification

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/Kybern-Nexus/kybern-api/internal/consulting"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/notification"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
)

const (
	testEventID = "67000000-0000-4000-8000-000000000301"
	testLeadID  = "67000000-0000-4000-8000-000000000302"
)

func TestHandlerDeliversPrivateLeadWithStableIdempotency(t *testing.T) {
	reader, sender, event := leadNotificationFixtures(t)
	reader.lead.Message = strings.Repeat("界", 400)
	handler, err := NewHandler(reader, sender, "consulting@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if err := handler.Handle(context.Background(), event); err != nil {
		t.Fatalf("Handle() first error = %v", err)
	}
	if err := handler.Handle(context.Background(), event); err != nil {
		t.Fatalf("Handle() replay error = %v", err)
	}
	if reader.calls != 2 || sender.readyCalls != 2 || len(sender.messages) != 2 {
		t.Fatalf("read/ready/send calls = %d/%d/%d", reader.calls, sender.readyCalls, len(sender.messages))
	}
	message := sender.messages[0]
	if message.Template != LeadReceivedTemplate || message.Recipient != "consulting@example.com" ||
		message.CorrelationID != event.ID || message.IdempotencyKey == event.ID ||
		message.IdempotencyKey != sender.messages[1].IdempotencyKey ||
		message.Parameters["lead_id"] != testLeadID ||
		message.Parameters["contact_email"] != reader.lead.Email ||
		message.Parameters["company"] != reader.lead.Company ||
		message.Parameters["role"] != reader.lead.Role ||
		message.Parameters["message_truncated"] != "true" {
		t.Fatalf("notification message = %+v", message)
	}
	preview := message.Parameters["message_preview"]
	if len(preview) > maximumPreviewBytes || !utf8.ValidString(preview) {
		t.Fatalf("preview bytes/valid = %d/%t", len(preview), utf8.ValidString(preview))
	}
	if err := message.Validate(); err != nil {
		t.Fatalf("message.Validate() error = %v", err)
	}
}

func TestHandlerChecksReadinessBeforeReadingPrivateLead(t *testing.T) {
	reader, sender, event := leadNotificationFixtures(t)
	sender.readyErr = errors.New("provider offline")
	handler, _ := NewHandler(reader, sender, "consulting@example.com")
	err := handler.Handle(context.Background(), event)
	if !errors.Is(err, notification.ErrDeliveryUnavailable) || reader.calls != 0 || len(sender.messages) != 0 {
		t.Fatalf("Handle() error/read/send = %v/%d/%d", err, reader.calls, len(sender.messages))
	}
}

func TestHandlerPropagatesSendFailureWithoutPrivateData(t *testing.T) {
	reader, sender, event := leadNotificationFixtures(t)
	sender.sendErr = errors.New("provider timeout")
	handler, _ := NewHandler(reader, sender, "consulting@example.com")
	err := handler.Handle(context.Background(), event)
	if !errors.Is(err, notification.ErrDeliveryUnavailable) {
		t.Fatalf("Handle() error = %v", err)
	}
	for _, private := range []string{reader.lead.Email, reader.lead.FirstName, reader.lead.Message} {
		if strings.Contains(err.Error(), private) {
			t.Fatalf("error exposed private lead data %q: %v", private, err)
		}
	}
}

func TestHandlerRejectsPersistedLeadMismatch(t *testing.T) {
	reader, sender, event := leadNotificationFixtures(t)
	reader.lead.SubmittedAt = reader.lead.SubmittedAt.Add(time.Second)
	handler, _ := NewHandler(reader, sender, "consulting@example.com")
	if err := handler.Handle(context.Background(), event); !errors.Is(err, ErrNotificationConflict) {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(sender.messages) != 0 {
		t.Fatal("mismatched lead was delivered")
	}
}

func TestDecodeLeadCreatedRejectsMalformedContracts(t *testing.T) {
	_, _, valid := leadNotificationFixtures(t)
	tests := []struct {
		name   string
		mutate func(*outbox.StoredEvent)
	}{
		{name: "type", mutate: func(event *outbox.StoredEvent) { event.Type = "consulting.lead.received.v1" }},
		{name: "version", mutate: func(event *outbox.StoredEvent) { event.Version = 2 }},
		{name: "source", mutate: func(event *outbox.StoredEvent) { event.Source = "consulting" }},
		{name: "event id", mutate: func(event *outbox.StoredEvent) { event.ID = "event" }},
		{name: "subject", mutate: func(event *outbox.StoredEvent) { event.Subject = testEventID }},
		{name: "occurred at", mutate: func(event *outbox.StoredEvent) { event.OccurredAt = event.OccurredAt.Add(time.Second) }},
		{name: "unknown field", mutate: func(event *outbox.StoredEvent) {
			event.Payload = append(event.Payload[:len(event.Payload)-1], []byte(`,"email":"private@example.com"}`)...)
		}},
		{name: "trailing value", mutate: func(event *outbox.StoredEvent) { event.Payload = append(event.Payload, []byte(` {}`)...) }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			event := valid
			event.Payload = append([]byte(nil), valid.Payload...)
			test.mutate(&event)
			if _, err := decodeLeadCreated(event); !errors.Is(err, ErrInvalidLeadCreatedEvent) {
				t.Fatalf("decodeLeadCreated() error = %v", err)
			}
		})
	}
}

func TestNewHandlerRejectsIncompleteConfiguration(t *testing.T) {
	reader, sender, _ := leadNotificationFixtures(t)
	for _, test := range []struct {
		name      string
		reader    LeadReader
		sender    notification.Sender
		recipient string
	}{
		{name: "reader", sender: sender, recipient: "consulting@example.com"},
		{name: "sender", reader: reader, recipient: "consulting@example.com"},
		{name: "recipient", reader: reader, sender: sender},
		{name: "display address", reader: reader, sender: sender, recipient: "Kybern <consulting@example.com>"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := NewHandler(test.reader, test.sender, test.recipient); !errors.Is(err, ErrNotificationUnavailable) {
				t.Fatalf("NewHandler() error = %v", err)
			}
		})
	}
}

type leadReaderStub struct {
	lead  consulting.Lead
	err   error
	calls int
}

func (stub *leadReaderStub) Lead(context.Context, consulting.LeadID) (consulting.Lead, error) {
	stub.calls++
	return stub.lead, stub.err
}

type senderStub struct {
	readyCalls int
	readyErr   error
	sendErr    error
	messages   []notification.Message
}

func (stub *senderStub) Ready(context.Context) error {
	stub.readyCalls++
	return stub.readyErr
}

func (stub *senderStub) Send(_ context.Context, message notification.Message) error {
	stub.messages = append(stub.messages, message)
	return stub.sendErr
}

func leadNotificationFixtures(t *testing.T) (*leadReaderStub, *senderStub, outbox.StoredEvent) {
	t.Helper()
	submittedAt := time.Date(2026, 9, 1, 10, 30, 0, 123000000, time.UTC)
	payload, err := json.Marshal(leadCreatedPayload{LeadID: testLeadID, SubmittedAt: submittedAt})
	if err != nil {
		t.Fatal(err)
	}
	reader := &leadReaderStub{lead: consulting.Lead{
		ID: testLeadID, FirstName: "Ada", LastName: "Lovelace",
		Email: "Ada@example.com", NormalizedEmail: "ada@example.com",
		Company: "Analytical Engines", Role: "Founder",
		Message: "We need help designing a reliable consulting platform.",
		Status:  consulting.LeadStatusNew, Version: 1,
		SubmittedAt: submittedAt, UpdatedAt: submittedAt,
	}}
	event := outbox.StoredEvent{ID: testEventID, Event: outbox.Event{
		Type: consulting.LeadCreatedEventType, Version: 1, Source: leadEventSource,
		Subject: testLeadID, Payload: payload, OccurredAt: submittedAt,
	}}
	return reader, &senderStub{}, event
}
