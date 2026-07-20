package outbox

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/jackc/pgx/v5"
)

const (
	StatusProcessing = "processing"
	StatusCompleted  = "completed"
	StatusFailed     = "failed"

	maxClaimBatchSize = 100
)

var (
	ErrInvalidClaim = errors.New("invalid outbox claim")
	ErrClaimLost    = errors.New("outbox claim is not owned by worker")
)

type ClaimRequest struct {
	WorkerID    string
	Limit       int
	Now         time.Time
	LockTimeout time.Duration
	MaxAttempts int
	EventTypes  []string
}

type FailureRequest struct {
	EventID     string
	WorkerID    string
	FailedAt    time.Time
	RetryAt     time.Time
	MaxAttempts int
}

type DeliveryState struct {
	ID          string
	Status      string
	Attempts    int
	AvailableAt time.Time
	LockedAt    *time.Time
	LockedBy    *string
	ProcessedAt *time.Time
}

type DeliveryRepository struct {
	db database.DBTX
}

func NewDeliveryRepository(db database.DBTX) *DeliveryRepository {
	return &DeliveryRepository{db: db}
}

func (r *DeliveryRepository) ClaimBatch(
	ctx context.Context,
	request ClaimRequest,
) ([]StoredEvent, error) {
	if r == nil || r.db == nil {
		return nil, errors.New("outbox delivery repository requires a database")
	}
	if err := validateClaimRequest(request); err != nil {
		return nil, err
	}

	lockExpiredAt := request.Now.Add(-request.LockTimeout)
	rows, err := r.db.Query(
		ctx,
		`WITH expired AS (
		    UPDATE shared.outbox_events
		    SET
		        status = 'failed',
		        locked_at = NULL,
		        locked_by = NULL,
		        processed_at = $3
		    WHERE status = 'processing'
		      AND locked_at <= $4
		      AND attempts >= $5
		    RETURNING id
		 ),
		 candidates AS (
		    SELECT event.id
		    FROM shared.outbox_events AS event
		    WHERE event.attempts < $5
		      AND (
		        (event.status = 'pending' AND event.available_at <= $3)
		        OR
		        (event.status = 'processing' AND event.locked_at <= $4)
		      )
		      AND (
		        $6::text[] IS NULL
		        OR event.event_type = ANY($6::text[])
		      )
		      AND NOT EXISTS (
		        SELECT 1
		        FROM expired
		        WHERE expired.id = event.id
		      )
		    ORDER BY event.available_at, event.created_at
		    FOR UPDATE OF event SKIP LOCKED
		    LIMIT $2
		 )
		 UPDATE shared.outbox_events AS event
		 SET
		    status = 'processing',
		    attempts = event.attempts + 1,
		    locked_at = $3,
		    locked_by = $1,
		    processed_at = NULL
		 FROM candidates
		 WHERE event.id = candidates.id
		 RETURNING
		    event.id::text,
		    event.event_type,
		    event.event_version,
		    event.source,
		    event.subject,
		    event.payload,
		    event.occurred_at,
		    event.correlation_id::text,
		    event.causation_id::text,
		    event.status,
		    event.attempts,
		    event.available_at,
		    event.locked_at,
		    event.locked_by,
		    event.created_at,
		    event.processed_at`,
		request.WorkerID,
		request.Limit,
		request.Now,
		lockExpiredAt,
		request.MaxAttempts,
		nullableStrings(request.EventTypes),
	)
	if err != nil {
		return nil, fmt.Errorf("claim outbox events: %w", err)
	}
	defer rows.Close()

	events := make([]StoredEvent, 0, request.Limit)
	for rows.Next() {
		event, err := scanStoredEvent(rows)
		if err != nil {
			return nil, fmt.Errorf("scan claimed outbox event: %w", err)
		}
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate claimed outbox events: %w", err)
	}
	return events, nil
}

func (r *DeliveryRepository) MarkCompleted(
	ctx context.Context,
	eventID string,
	workerID string,
	completedAt time.Time,
) (DeliveryState, error) {
	if r == nil || r.db == nil {
		return DeliveryState{}, errors.New(
			"outbox delivery repository requires a database",
		)
	}
	if err := validateOwnedClaim(eventID, workerID, completedAt); err != nil {
		return DeliveryState{}, err
	}

	state, err := scanDeliveryState(r.db.QueryRow(
		ctx,
		`UPDATE shared.outbox_events
		 SET
		    status = 'completed',
		    locked_at = NULL,
		    locked_by = NULL,
		    processed_at = $3
		 WHERE id = $1::uuid
		   AND status = 'processing'
		   AND locked_by = $2
		 RETURNING
		    id::text,
		    status,
		    attempts,
		    available_at,
		    locked_at,
		    locked_by,
		    processed_at`,
		eventID,
		workerID,
		completedAt,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return DeliveryState{}, claimLost(eventID, workerID)
	}
	if err != nil {
		return DeliveryState{}, fmt.Errorf("complete outbox event: %w", err)
	}
	return state, nil
}

func (r *DeliveryRepository) RecordFailure(
	ctx context.Context,
	request FailureRequest,
) (DeliveryState, error) {
	if r == nil || r.db == nil {
		return DeliveryState{}, errors.New(
			"outbox delivery repository requires a database",
		)
	}
	if err := validateFailureRequest(request); err != nil {
		return DeliveryState{}, err
	}

	state, err := scanDeliveryState(r.db.QueryRow(
		ctx,
		`UPDATE shared.outbox_events
		 SET
		    status = CASE
		        WHEN attempts >= $5 THEN 'failed'
		        ELSE 'pending'
		    END,
		    available_at = CASE
		        WHEN attempts >= $5 THEN available_at
		        ELSE $4::timestamptz
		    END,
		    locked_at = NULL,
		    locked_by = NULL,
		    processed_at = CASE
		        WHEN attempts >= $5 THEN $3::timestamptz
		        ELSE NULL::timestamptz
		    END
		 WHERE id = $1::uuid
		   AND status = 'processing'
		   AND locked_by = $2
		 RETURNING
		    id::text,
		    status,
		    attempts,
		    available_at,
		    locked_at,
		    locked_by,
		    processed_at`,
		request.EventID,
		request.WorkerID,
		request.FailedAt,
		request.RetryAt,
		request.MaxAttempts,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return DeliveryState{}, claimLost(
			request.EventID,
			request.WorkerID,
		)
	}
	if err != nil {
		return DeliveryState{}, fmt.Errorf("record outbox failure: %w", err)
	}
	return state, nil
}

func validateClaimRequest(request ClaimRequest) error {
	switch {
	case strings.TrimSpace(request.WorkerID) == "":
		return invalidClaimField("worker_id", "is required")
	case request.Limit < 1:
		return invalidClaimField("limit", "must be greater than zero")
	case request.Limit > maxClaimBatchSize:
		return invalidClaimField(
			"limit",
			fmt.Sprintf("must not exceed %d", maxClaimBatchSize),
		)
	case request.Now.IsZero():
		return invalidClaimField("now", "is required")
	case request.LockTimeout <= 0:
		return invalidClaimField(
			"lock_timeout",
			"must be greater than zero",
		)
	case request.MaxAttempts < 1:
		return invalidClaimField(
			"max_attempts",
			"must be greater than zero",
		)
	}
	for _, eventType := range request.EventTypes {
		if strings.TrimSpace(eventType) == "" {
			return invalidClaimField(
				"event_types",
				"must not contain blank values",
			)
		}
	}
	return nil
}

func validateOwnedClaim(
	eventID string,
	workerID string,
	at time.Time,
) error {
	switch {
	case !isCanonicalUUID(eventID):
		return invalidClaimField("event_id", "must be a canonical UUID")
	case strings.TrimSpace(workerID) == "":
		return invalidClaimField("worker_id", "is required")
	case at.IsZero():
		return invalidClaimField("timestamp", "is required")
	default:
		return nil
	}
}

func validateFailureRequest(request FailureRequest) error {
	if err := validateOwnedClaim(
		request.EventID,
		request.WorkerID,
		request.FailedAt,
	); err != nil {
		return err
	}
	switch {
	case request.RetryAt.IsZero():
		return invalidClaimField("retry_at", "is required")
	case request.RetryAt.Before(request.FailedAt):
		return invalidClaimField(
			"retry_at",
			"must not be before failed_at",
		)
	case request.MaxAttempts < 1:
		return invalidClaimField(
			"max_attempts",
			"must be greater than zero",
		)
	default:
		return nil
	}
}

func invalidClaimField(name string, reason string) error {
	return fmt.Errorf("%w: %s %s", ErrInvalidClaim, name, reason)
}

func nullableStrings(values []string) any {
	if len(values) == 0 {
		return nil
	}
	return values
}

func claimLost(eventID string, workerID string) error {
	return fmt.Errorf(
		"%w: event %s worker %s",
		ErrClaimLost,
		eventID,
		workerID,
	)
}

func scanStoredEvent(row pgx.Row) (StoredEvent, error) {
	var stored StoredEvent
	err := row.Scan(
		&stored.ID,
		&stored.Type,
		&stored.Version,
		&stored.Source,
		&stored.Subject,
		&stored.Payload,
		&stored.OccurredAt,
		&stored.CorrelationID,
		&stored.CausationID,
		&stored.Status,
		&stored.Attempts,
		&stored.AvailableAt,
		&stored.LockedAt,
		&stored.LockedBy,
		&stored.CreatedAt,
		&stored.ProcessedAt,
	)
	return stored, err
}

func scanDeliveryState(row pgx.Row) (DeliveryState, error) {
	var state DeliveryState
	err := row.Scan(
		&state.ID,
		&state.Status,
		&state.Attempts,
		&state.AvailableAt,
		&state.LockedAt,
		&state.LockedBy,
		&state.ProcessedAt,
	)
	return state, err
}
