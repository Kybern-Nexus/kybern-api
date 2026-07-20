package outbox

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestRepositoryEnqueue(t *testing.T) {
	occurredAt := time.Date(2026, 7, 20, 15, 0, 0, 0, time.UTC)
	availableAt := occurredAt.Add(time.Second)
	createdAt := occurredAt.Add(2 * time.Second)
	correlationID := "11111111-1111-4111-8111-111111111111"
	causationID := "22222222-2222-4222-8222-222222222222"

	tx := &fakeTransaction{
		row: fakeRow{scan: func(dest ...any) error {
			*dest[0].(*string) = "33333333-3333-4333-8333-333333333333"
			*dest[1].(*string) = StatusPending
			*dest[2].(*int) = 0
			*dest[3].(*time.Time) = availableAt
			*dest[4].(*time.Time) = createdAt
			return nil
		}},
	}
	repository := &Repository{tx: tx}
	event := Event{
		Type:          "academy.enrollment.created.v1",
		Version:       1,
		Source:        "academy",
		Subject:       "enrollment:42",
		Payload:       json.RawMessage(`{"enrollment_id":"42"}`),
		OccurredAt:    occurredAt,
		CorrelationID: &correlationID,
		CausationID:   &causationID,
	}

	stored, err := repository.Enqueue(context.Background(), event)
	if err != nil {
		t.Fatalf("Enqueue() error = %v", err)
	}
	if stored.ID != "33333333-3333-4333-8333-333333333333" {
		t.Errorf("Enqueue() ID = %q", stored.ID)
	}
	if stored.Status != StatusPending || stored.Attempts != 0 {
		t.Errorf(
			"Enqueue() delivery state = %q/%d",
			stored.Status,
			stored.Attempts,
		)
	}
	if stored.AvailableAt != availableAt || stored.CreatedAt != createdAt {
		t.Errorf(
			"Enqueue() timestamps = %v/%v",
			stored.AvailableAt,
			stored.CreatedAt,
		)
	}
	if !strings.Contains(tx.query, "INSERT INTO shared.outbox_events") {
		t.Errorf("Enqueue() query = %q", tx.query)
	}
	if len(tx.arguments) != 8 {
		t.Fatalf("Enqueue() argument count = %d, want 8", len(tx.arguments))
	}
	if tx.arguments[6] != correlationID || tx.arguments[7] != causationID {
		t.Errorf(
			"Enqueue() trace arguments = %v/%v",
			tx.arguments[6],
			tx.arguments[7],
		)
	}
}

func TestRepositoryEnqueueValidatesEvent(t *testing.T) {
	valid := Event{
		Type:       "academy.enrollment.created.v1",
		Version:    1,
		Source:     "academy",
		Subject:    "enrollment:42",
		Payload:    json.RawMessage(`{"enrollment_id":"42"}`),
		OccurredAt: time.Now(),
	}
	invalidUUID := "not-a-uuid"

	tests := []struct {
		name   string
		mutate func(*Event)
		field  string
	}{
		{
			name:   "type",
			mutate: func(event *Event) { event.Type = " " },
			field:  "type",
		},
		{
			name:   "version",
			mutate: func(event *Event) { event.Version = 0 },
			field:  "version",
		},
		{
			name:   "source",
			mutate: func(event *Event) { event.Source = "" },
			field:  "source",
		},
		{
			name:   "subject",
			mutate: func(event *Event) { event.Subject = "" },
			field:  "subject",
		},
		{
			name:   "missing payload",
			mutate: func(event *Event) { event.Payload = nil },
			field:  "payload",
		},
		{
			name: "invalid payload",
			mutate: func(event *Event) {
				event.Payload = json.RawMessage(`{`)
			},
			field: "payload",
		},
		{
			name: "occurred at",
			mutate: func(event *Event) {
				event.OccurredAt = time.Time{}
			},
			field: "occurred_at",
		},
		{
			name: "correlation ID",
			mutate: func(event *Event) {
				event.CorrelationID = &invalidUUID
			},
			field: "correlation_id",
		},
		{
			name: "causation ID",
			mutate: func(event *Event) {
				event.CausationID = &invalidUUID
			},
			field: "causation_id",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			event := valid
			test.mutate(&event)
			tx := &fakeTransaction{}

			_, err := (&Repository{tx: tx}).Enqueue(
				context.Background(),
				event,
			)
			if !errors.Is(err, ErrInvalidEvent) {
				t.Fatalf("Enqueue() error = %v, want ErrInvalidEvent", err)
			}
			if !strings.Contains(err.Error(), test.field) {
				t.Errorf(
					"Enqueue() error = %q, want field %q",
					err,
					test.field,
				)
			}
			if tx.queryCalls != 0 {
				t.Errorf("Enqueue() query calls = %d, want 0", tx.queryCalls)
			}
		})
	}
}

func TestRepositoryEnqueueRequiresTransaction(t *testing.T) {
	repository := NewRepository(nil)

	_, err := repository.Enqueue(context.Background(), Event{})
	if err == nil || !strings.Contains(err.Error(), "requires") {
		t.Errorf("Enqueue() error = %v, want transaction error", err)
	}
}

func TestRepositoryEnqueueWrapsDatabaseError(t *testing.T) {
	wantErr := errors.New("database unavailable")
	tx := &fakeTransaction{row: fakeRow{scan: func(...any) error {
		return wantErr
	}}}

	_, err := (&Repository{tx: tx}).Enqueue(context.Background(), Event{
		Type:       "academy.enrollment.created.v1",
		Version:    1,
		Source:     "academy",
		Subject:    "enrollment:42",
		Payload:    json.RawMessage(`{}`),
		OccurredAt: time.Now(),
	})
	if !errors.Is(err, wantErr) {
		t.Errorf("Enqueue() error = %v, want wrapped database error", err)
	}
}

type fakeTransaction struct {
	query      string
	arguments  []any
	row        pgx.Row
	queryCalls int
}

func (*fakeTransaction) Exec(
	context.Context,
	string,
	...any,
) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, errors.New("unexpected Exec call")
}

func (*fakeTransaction) Query(
	context.Context,
	string,
	...any,
) (pgx.Rows, error) {
	return nil, errors.New("unexpected Query call")
}

func (tx *fakeTransaction) QueryRow(
	_ context.Context,
	query string,
	arguments ...any,
) pgx.Row {
	tx.queryCalls++
	tx.query = query
	tx.arguments = arguments
	if tx.row == nil {
		return fakeRow{scan: func(...any) error {
			return errors.New("unexpected QueryRow call")
		}}
	}
	return tx.row
}

type fakeRow struct {
	scan func(...any) error
}

func (row fakeRow) Scan(dest ...any) error {
	return row.scan(dest...)
}
