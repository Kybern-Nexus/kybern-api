package outbox

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestClaimBatchValidatesRequest(t *testing.T) {
	valid := ClaimRequest{
		WorkerID:    "worker-1",
		Limit:       10,
		Now:         time.Now(),
		LockTimeout: time.Minute,
		MaxAttempts: 3,
	}

	tests := []struct {
		name   string
		mutate func(*ClaimRequest)
		field  string
	}{
		{
			name:   "worker ID",
			mutate: func(request *ClaimRequest) { request.WorkerID = " " },
			field:  "worker_id",
		},
		{
			name:   "zero limit",
			mutate: func(request *ClaimRequest) { request.Limit = 0 },
			field:  "limit",
		},
		{
			name: "oversized limit",
			mutate: func(request *ClaimRequest) {
				request.Limit = maxClaimBatchSize + 1
			},
			field: "limit",
		},
		{
			name:   "now",
			mutate: func(request *ClaimRequest) { request.Now = time.Time{} },
			field:  "now",
		},
		{
			name: "lock timeout",
			mutate: func(request *ClaimRequest) {
				request.LockTimeout = 0
			},
			field: "lock_timeout",
		},
		{
			name: "max attempts",
			mutate: func(request *ClaimRequest) {
				request.MaxAttempts = 0
			},
			field: "max_attempts",
		},
		{
			name: "blank event type",
			mutate: func(request *ClaimRequest) {
				request.EventTypes = []string{"platform.valid.v1", " "}
			},
			field: "event_types",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := valid
			test.mutate(&request)

			_, err := NewDeliveryRepository(&fakeTransaction{}).
				ClaimBatch(context.Background(), request)
			if !errors.Is(err, ErrInvalidClaim) {
				t.Fatalf("ClaimBatch() error = %v, want ErrInvalidClaim", err)
			}
			if !strings.Contains(err.Error(), test.field) {
				t.Errorf(
					"ClaimBatch() error = %q, want field %q",
					err,
					test.field,
				)
			}
		})
	}
}

func TestMarkCompleted(t *testing.T) {
	completedAt := time.Now().UTC()
	eventID := "11111111-1111-4111-8111-111111111111"
	tx := &fakeTransaction{row: deliveryRow(
		eventID,
		StatusCompleted,
		1,
		completedAt,
		nil,
		nil,
		&completedAt,
	)}

	state, err := NewDeliveryRepository(tx).MarkCompleted(
		context.Background(),
		eventID,
		"worker-1",
		completedAt,
	)
	if err != nil {
		t.Fatalf("MarkCompleted() error = %v", err)
	}
	if state.Status != StatusCompleted ||
		state.ProcessedAt == nil ||
		!state.ProcessedAt.Equal(completedAt) {
		t.Errorf("MarkCompleted() state = %+v", state)
	}
	if !strings.Contains(tx.query, "status = 'completed'") {
		t.Errorf("MarkCompleted() query = %q", tx.query)
	}
}

func TestRecordFailure(t *testing.T) {
	failedAt := time.Now().UTC()
	retryAt := failedAt.Add(time.Minute)
	eventID := "11111111-1111-4111-8111-111111111111"
	tx := &fakeTransaction{row: deliveryRow(
		eventID,
		StatusPending,
		1,
		retryAt,
		nil,
		nil,
		nil,
	)}

	state, err := NewDeliveryRepository(tx).RecordFailure(
		context.Background(),
		FailureRequest{
			EventID:     eventID,
			WorkerID:    "worker-1",
			FailedAt:    failedAt,
			RetryAt:     retryAt,
			MaxAttempts: 3,
		},
	)
	if err != nil {
		t.Fatalf("RecordFailure() error = %v", err)
	}
	if state.Status != StatusPending ||
		!state.AvailableAt.Equal(retryAt) {
		t.Errorf("RecordFailure() state = %+v", state)
	}
	if !strings.Contains(tx.query, "attempts >=") {
		t.Errorf("RecordFailure() query = %q", tx.query)
	}
}

func TestDeliveryUpdatesRejectLostClaim(t *testing.T) {
	eventID := "11111111-1111-4111-8111-111111111111"
	at := time.Now()

	tests := []struct {
		name string
		run  func(*DeliveryRepository) error
	}{
		{
			name: "complete",
			run: func(repository *DeliveryRepository) error {
				_, err := repository.MarkCompleted(
					context.Background(),
					eventID,
					"wrong-worker",
					at,
				)
				return err
			},
		},
		{
			name: "failure",
			run: func(repository *DeliveryRepository) error {
				_, err := repository.RecordFailure(
					context.Background(),
					FailureRequest{
						EventID:     eventID,
						WorkerID:    "wrong-worker",
						FailedAt:    at,
						RetryAt:     at.Add(time.Minute),
						MaxAttempts: 3,
					},
				)
				return err
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			tx := &fakeTransaction{row: fakeRow{scan: func(...any) error {
				return pgx.ErrNoRows
			}}}
			if err := test.run(NewDeliveryRepository(tx)); !errors.Is(
				err,
				ErrClaimLost,
			) {
				t.Errorf("%s error = %v, want ErrClaimLost", test.name, err)
			}
		})
	}
}

func TestFailureRequestValidatesRetryPolicy(t *testing.T) {
	at := time.Now()
	_, err := NewDeliveryRepository(&fakeTransaction{}).RecordFailure(
		context.Background(),
		FailureRequest{
			EventID:     "11111111-1111-4111-8111-111111111111",
			WorkerID:    "worker-1",
			FailedAt:    at,
			RetryAt:     at.Add(-time.Second),
			MaxAttempts: 3,
		},
	)
	if !errors.Is(err, ErrInvalidClaim) ||
		!strings.Contains(err.Error(), "retry_at") {
		t.Errorf(
			"RecordFailure() error = %v, want retry_at validation",
			err,
		)
	}
}

func deliveryRow(
	id string,
	status string,
	attempts int,
	availableAt time.Time,
	lockedAt *time.Time,
	lockedBy *string,
	processedAt *time.Time,
) fakeRow {
	return fakeRow{scan: func(dest ...any) error {
		*dest[0].(*string) = id
		*dest[1].(*string) = status
		*dest[2].(*int) = attempts
		*dest[3].(*time.Time) = availableAt
		*dest[4].(**time.Time) = lockedAt
		*dest[5].(**string) = lockedBy
		*dest[6].(**time.Time) = processedAt
		return nil
	}}
}
