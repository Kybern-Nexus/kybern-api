package outbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
)

const StatusPending = "pending"

var ErrInvalidEvent = errors.New("invalid outbox event")

type Event struct {
	Type          string
	Version       int
	Source        string
	Subject       string
	Payload       json.RawMessage
	OccurredAt    time.Time
	CorrelationID *string
	CausationID   *string
}

type StoredEvent struct {
	Event
	ID          string
	Status      string
	Attempts    int
	AvailableAt time.Time
	LockedAt    *time.Time
	LockedBy    *string
	CreatedAt   time.Time
	ProcessedAt *time.Time
}

type Repository struct {
	tx database.DBTX
}

func NewRepository(tx database.Transaction) *Repository {
	return &Repository{tx: tx}
}

func (r *Repository) Enqueue(
	ctx context.Context,
	event Event,
) (StoredEvent, error) {
	if r == nil || r.tx == nil {
		return StoredEvent{}, errors.New(
			"outbox repository requires a database transaction",
		)
	}
	if err := validateEvent(event); err != nil {
		return StoredEvent{}, err
	}

	stored := StoredEvent{Event: event}
	err := r.tx.QueryRow(
		ctx,
		`INSERT INTO shared.outbox_events (
		    event_type,
		    event_version,
		    source,
		    subject,
		    payload,
		    occurred_at,
		    correlation_id,
		    causation_id
		 ) VALUES ($1, $2, $3, $4, $5, $6, $7::uuid, $8::uuid)
		 RETURNING
		    id::text,
		    status,
		    attempts,
		    available_at,
		    created_at`,
		event.Type,
		event.Version,
		event.Source,
		event.Subject,
		event.Payload,
		event.OccurredAt,
		nullableString(event.CorrelationID),
		nullableString(event.CausationID),
	).Scan(
		&stored.ID,
		&stored.Status,
		&stored.Attempts,
		&stored.AvailableAt,
		&stored.CreatedAt,
	)
	if err != nil {
		return StoredEvent{}, fmt.Errorf("enqueue outbox event: %w", err)
	}
	return stored, nil
}

func validateEvent(event Event) error {
	switch {
	case strings.TrimSpace(event.Type) == "":
		return invalidField("type", "is required")
	case event.Version < 1:
		return invalidField("version", "must be greater than zero")
	case strings.TrimSpace(event.Source) == "":
		return invalidField("source", "is required")
	case strings.TrimSpace(event.Subject) == "":
		return invalidField("subject", "is required")
	case len(event.Payload) == 0:
		return invalidField("payload", "is required")
	case !json.Valid(event.Payload):
		return invalidField("payload", "must be valid JSON")
	case event.OccurredAt.IsZero():
		return invalidField("occurred_at", "is required")
	}

	if err := validateOptionalUUID("correlation_id", event.CorrelationID); err != nil {
		return err
	}
	return validateOptionalUUID("causation_id", event.CausationID)
}

func validateOptionalUUID(name string, value *string) error {
	if value == nil {
		return nil
	}
	if !isCanonicalUUID(*value) {
		return invalidField(name, "must be a canonical UUID")
	}
	return nil
}

func isCanonicalUUID(value string) bool {
	if len(value) != 36 {
		return false
	}
	for i := range value {
		switch i {
		case 8, 13, 18, 23:
			if value[i] != '-' {
				return false
			}
		default:
			if !isHex(value[i]) {
				return false
			}
		}
	}
	return true
}

func isHex(value byte) bool {
	return value >= '0' && value <= '9' ||
		value >= 'a' && value <= 'f' ||
		value >= 'A' && value <= 'F'
}

func invalidField(name string, reason string) error {
	return fmt.Errorf("%w: %s %s", ErrInvalidEvent, name, reason)
}

func nullableString(value *string) any {
	if value == nil {
		return nil
	}
	return *value
}
