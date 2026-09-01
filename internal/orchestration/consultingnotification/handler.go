// Package consultingnotification coordinates internal notification delivery for
// committed Consulting lead events without moving private lead data into the
// shared outbox.
package consultingnotification

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Kybern-Nexus/kybern-api/internal/consulting"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/notification"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
	"github.com/google/uuid"
)

const (
	LeadReceivedTemplate = "consulting.lead.received.v1"
	leadEventSource      = "kybern-api/consulting"
	maximumPreviewBytes  = 900
)

var (
	ErrInvalidLeadCreatedEvent = errors.New("invalid Consulting lead-created event")
	ErrNotificationUnavailable = errors.New("Consulting notification is unavailable")
	ErrNotificationConflict    = errors.New("Consulting notification conflicts with persisted lead")
)

type LeadReader interface {
	Lead(context.Context, consulting.LeadID) (consulting.Lead, error)
}

type Handler struct {
	leads     LeadReader
	sender    notification.Sender
	recipient string
}

func NewHandler(leads LeadReader, sender notification.Sender, recipient string) (*Handler, error) {
	if leads == nil || sender == nil || !validRecipient(recipient) {
		return nil, ErrNotificationUnavailable
	}
	return &Handler{leads: leads, sender: sender, recipient: recipient}, nil
}

func (handler *Handler) Handle(ctx context.Context, event outbox.StoredEvent) error {
	if handler == nil || handler.leads == nil || handler.sender == nil ||
		!validRecipient(handler.recipient) {
		return ErrNotificationUnavailable
	}
	payload, err := decodeLeadCreated(event)
	if err != nil {
		return err
	}
	// Check transport readiness before loading private lead data. This keeps PII
	// inside Consulting when no provider handoff can be attempted.
	if err := handler.sender.Ready(ctx); err != nil {
		return fmt.Errorf("%w: delivery readiness: %w", notification.ErrDeliveryUnavailable, err)
	}
	lead, err := handler.leads.Lead(ctx, consulting.LeadID(payload.LeadID))
	if err != nil {
		return fmt.Errorf("read Consulting lead %s for notification: %w", payload.LeadID, err)
	}
	if lead.ID != consulting.LeadID(payload.LeadID) ||
		!lead.SubmittedAt.Equal(payload.SubmittedAt) ||
		!lead.SubmittedAt.Equal(event.OccurredAt) {
		return fmt.Errorf("%w: lead %s", ErrNotificationConflict, payload.LeadID)
	}

	preview := boundedPreview(lead.Message)
	parameters := map[string]string{
		"lead_id":           string(lead.ID),
		"first_name":        lead.FirstName,
		"last_name":         lead.LastName,
		"contact_email":     lead.Email,
		"message_preview":   preview,
		"message_truncated": fmt.Sprintf("%t", len(lead.Message) > len(preview)),
		"submitted_at":      lead.SubmittedAt.UTC().Format(time.RFC3339Nano),
	}
	if lead.Company != "" {
		parameters["company"] = lead.Company
	}
	if lead.Role != "" {
		parameters["role"] = lead.Role
	}
	message := notification.Message{
		CorrelationID: event.ID,
		IdempotencyKey: uuid.NewHash(
			sha256.New(), uuid.MustParse(event.ID),
			[]byte(LeadReceivedTemplate+"\x00"+handler.recipient), 8,
		).String(),
		Template:   LeadReceivedTemplate,
		Recipient:  handler.recipient,
		Parameters: parameters,
	}
	if err := message.Validate(); err != nil {
		return fmt.Errorf("%w: construct notification for lead %s: %w", ErrNotificationConflict, payload.LeadID, err)
	}
	if err := handler.sender.Send(ctx, message); err != nil {
		return fmt.Errorf("%w: send Consulting lead notification: %w", notification.ErrDeliveryUnavailable, err)
	}
	return nil
}

type leadCreatedPayload struct {
	LeadID      string    `json:"leadId"`
	SubmittedAt time.Time `json:"submittedAt"`
}

func decodeLeadCreated(event outbox.StoredEvent) (leadCreatedPayload, error) {
	if event.Type != consulting.LeadCreatedEventType || event.Version != 1 ||
		event.Source != leadEventSource || !canonicalUUID(event.ID) ||
		!canonicalUUID(event.Subject) || event.OccurredAt.IsZero() ||
		len(event.Payload) == 0 {
		return leadCreatedPayload{}, ErrInvalidLeadCreatedEvent
	}
	decoder := json.NewDecoder(bytes.NewReader(event.Payload))
	decoder.DisallowUnknownFields()
	var payload leadCreatedPayload
	if err := decoder.Decode(&payload); err != nil {
		return leadCreatedPayload{}, fmt.Errorf("%w: decode payload", ErrInvalidLeadCreatedEvent)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return leadCreatedPayload{}, fmt.Errorf("%w: trailing payload content", ErrInvalidLeadCreatedEvent)
	}
	if !canonicalUUID(payload.LeadID) || payload.LeadID != event.Subject ||
		payload.SubmittedAt.IsZero() || !payload.SubmittedAt.Equal(event.OccurredAt) {
		return leadCreatedPayload{}, ErrInvalidLeadCreatedEvent
	}
	return payload, nil
}

func validRecipient(value string) bool {
	if value == "" || value != strings.TrimSpace(value) {
		return false
	}
	address, err := mail.ParseAddress(value)
	return err == nil && address.Address == value
}

func boundedPreview(value string) string {
	if len(value) <= maximumPreviewBytes {
		return value
	}
	end := maximumPreviewBytes
	for end > 0 && !utf8.ValidString(value[:end]) {
		end--
	}
	return strings.TrimSpace(value[:end])
}

func canonicalUUID(value string) bool {
	parsed, err := uuid.Parse(value)
	return err == nil && parsed.String() == value
}
