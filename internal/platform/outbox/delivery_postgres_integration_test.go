package outbox_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
)

func TestDeliveryClaimingIsConcurrentSafeAgainstPostgreSQL(t *testing.T) {
	if testing.Short() {
		t.Skip("real PostgreSQL validation is disabled in short mode")
	}

	adminURL := testDatabaseURL(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	testURL := createTestDatabase(t, ctx, adminURL)
	migrateTestDatabase(t, ctx, testURL)

	pool, err := database.Open(ctx, testURL)
	if err != nil {
		t.Fatalf("open test database pool: %v", err)
	}
	t.Cleanup(pool.Close)

	enqueueDeliveryEvents(t, ctx, pool, 12)

	claimAt := time.Now().UTC().Add(time.Second)
	lockTimeout := time.Minute
	claims := claimConcurrently(
		t,
		ctx,
		outbox.NewDeliveryRepository(pool),
		claimAt,
		lockTimeout,
	)

	if len(claims) != 12 {
		t.Fatalf("unique claimed event count = %d, want 12", len(claims))
	}

	claimed := make([]claimedEvent, 0, len(claims))
	for _, claim := range claims {
		claimed = append(claimed, claim)
	}
	retryEvent := claimed[0]
	staleEvent := claimed[1]

	repository := outbox.NewDeliveryRepository(pool)
	for _, claim := range claimed[2:] {
		state, err := repository.MarkCompleted(
			ctx,
			claim.event.ID,
			claim.workerID,
			claimAt.Add(time.Second),
		)
		if err != nil {
			t.Fatalf("complete claimed event %s: %v", claim.event.ID, err)
		}
		if state.Status != outbox.StatusCompleted {
			t.Errorf("completed state = %+v", state)
		}
	}

	if _, err := repository.MarkCompleted(
		ctx,
		staleEvent.event.ID,
		"wrong-worker",
		claimAt.Add(time.Second),
	); !errors.Is(err, outbox.ErrClaimLost) {
		t.Fatalf("wrong-owner completion error = %v, want ErrClaimLost", err)
	}

	retryAt := claimAt.Add(30 * time.Second)
	retryState, err := repository.RecordFailure(
		ctx,
		outbox.FailureRequest{
			EventID:     retryEvent.event.ID,
			WorkerID:    retryEvent.workerID,
			FailedAt:    claimAt.Add(time.Second),
			RetryAt:     retryAt,
			MaxAttempts: 3,
		},
	)
	if err != nil {
		t.Fatalf("schedule retry: %v", err)
	}
	if retryState.Status != outbox.StatusPending ||
		retryState.Attempts != 1 ||
		!retryState.AvailableAt.Equal(retryAt) {
		t.Errorf("scheduled retry state = %+v", retryState)
	}

	early, err := repository.ClaimBatch(ctx, outbox.ClaimRequest{
		WorkerID:    "early-worker",
		Limit:       12,
		Now:         retryAt.Add(-time.Second),
		LockTimeout: lockTimeout,
		MaxAttempts: 3,
	})
	if err != nil {
		t.Fatalf("claim before retry availability: %v", err)
	}
	if len(early) != 0 {
		t.Errorf("early claim count = %d, want 0", len(early))
	}

	retried, err := repository.ClaimBatch(ctx, outbox.ClaimRequest{
		WorkerID:    "retry-worker",
		Limit:       12,
		Now:         retryAt,
		LockTimeout: lockTimeout,
		MaxAttempts: 3,
	})
	if err != nil {
		t.Fatalf("claim scheduled retry: %v", err)
	}
	if len(retried) != 1 ||
		retried[0].ID != retryEvent.event.ID ||
		retried[0].Attempts != 2 {
		t.Fatalf("retried events = %+v", retried)
	}

	failedAt := retryAt.Add(time.Second)
	failedState, err := repository.RecordFailure(
		ctx,
		outbox.FailureRequest{
			EventID:     retryEvent.event.ID,
			WorkerID:    "retry-worker",
			FailedAt:    failedAt,
			RetryAt:     retryAt.Add(time.Minute),
			MaxAttempts: 2,
		},
	)
	if err != nil {
		t.Fatalf("record terminal failure: %v", err)
	}
	if failedState.Status != outbox.StatusFailed ||
		failedState.Attempts != 2 ||
		failedState.ProcessedAt == nil ||
		!failedState.ProcessedAt.Equal(failedAt) {
		t.Errorf("terminal failure state = %+v", failedState)
	}

	reclaimedAt := claimAt.Add(lockTimeout + time.Second)
	reclaimed, err := repository.ClaimBatch(ctx, outbox.ClaimRequest{
		WorkerID:    "recovery-worker",
		Limit:       12,
		Now:         reclaimedAt,
		LockTimeout: lockTimeout,
		MaxAttempts: 3,
	})
	if err != nil {
		t.Fatalf("reclaim expired lock: %v", err)
	}
	if len(reclaimed) != 1 ||
		reclaimed[0].ID != staleEvent.event.ID ||
		reclaimed[0].Attempts != 2 ||
		reclaimed[0].LockedBy == nil ||
		*reclaimed[0].LockedBy != "recovery-worker" {
		t.Fatalf("reclaimed events = %+v", reclaimed)
	}

	if _, err := repository.MarkCompleted(
		ctx,
		staleEvent.event.ID,
		"recovery-worker",
		reclaimedAt.Add(time.Second),
	); err != nil {
		t.Fatalf("complete reclaimed event: %v", err)
	}

	assertFinalDeliveryStates(t, ctx, pool)
	assertExpiredFinalAttemptFails(
		t,
		ctx,
		pool,
		repository,
		reclaimedAt.Add(2*time.Second),
		lockTimeout,
	)

	remaining, err := repository.ClaimBatch(ctx, outbox.ClaimRequest{
		WorkerID:    "final-worker",
		Limit:       12,
		Now:         reclaimedAt.Add(time.Hour),
		LockTimeout: lockTimeout,
		MaxAttempts: 3,
	})
	if err != nil {
		t.Fatalf("final claim: %v", err)
	}
	if len(remaining) != 0 {
		t.Errorf("final claim count = %d, want 0", len(remaining))
	}
}

func assertExpiredFinalAttemptFails(
	t *testing.T,
	ctx context.Context,
	pool *database.Pool,
	repository *outbox.DeliveryRepository,
	claimAt time.Time,
	lockTimeout time.Duration,
) {
	t.Helper()

	enqueueDeliveryEvents(t, ctx, pool, 1)
	claimed, err := repository.ClaimBatch(ctx, outbox.ClaimRequest{
		WorkerID:    "crash-worker",
		Limit:       1,
		Now:         claimAt,
		LockTimeout: lockTimeout,
		MaxAttempts: 1,
	})
	if err != nil {
		t.Fatalf("claim final-attempt crash event: %v", err)
	}
	if len(claimed) != 1 || claimed[0].Attempts != 1 {
		t.Fatalf("final-attempt crash claim = %+v", claimed)
	}

	expiredAt := claimAt.Add(lockTimeout + time.Second)
	reaped, err := repository.ClaimBatch(ctx, outbox.ClaimRequest{
		WorkerID:    "reaper-worker",
		Limit:       1,
		Now:         expiredAt,
		LockTimeout: lockTimeout,
		MaxAttempts: 1,
	})
	if err != nil {
		t.Fatalf("reap expired final attempt: %v", err)
	}
	if len(reaped) != 0 {
		t.Errorf("reaped final-attempt claim count = %d, want 0", len(reaped))
	}

	var (
		status      string
		attempts    int
		lockedAt    *time.Time
		lockedBy    *string
		processedAt *time.Time
	)
	if err := pool.QueryRow(
		ctx,
		`SELECT status, attempts, locked_at, locked_by, processed_at
		 FROM shared.outbox_events
		 WHERE id = $1::uuid`,
		claimed[0].ID,
	).Scan(
		&status,
		&attempts,
		&lockedAt,
		&lockedBy,
		&processedAt,
	); err != nil {
		t.Fatalf("query expired final attempt: %v", err)
	}
	if status != outbox.StatusFailed ||
		attempts != 1 ||
		lockedAt != nil ||
		lockedBy != nil ||
		processedAt == nil ||
		!processedAt.Equal(expiredAt) {
		t.Errorf(
			"expired final attempt = %q/%d/%v/%v/%v",
			status,
			attempts,
			lockedAt,
			lockedBy,
			processedAt,
		)
	}
}

type claimedEvent struct {
	event    outbox.StoredEvent
	workerID string
}

type claimResult struct {
	events   []outbox.StoredEvent
	workerID string
	err      error
}

func testDatabaseURL(t *testing.T) string {
	t.Helper()

	value := os.Getenv(testDatabaseURLEnv)
	if value == "" {
		t.Skipf("%s is not set", testDatabaseURLEnv)
	}
	return value
}

func enqueueDeliveryEvents(
	t *testing.T,
	ctx context.Context,
	pool *database.Pool,
	count int,
) {
	t.Helper()

	err := pool.WithinTransaction(ctx, func(tx database.Transaction) error {
		repository := outbox.NewRepository(tx)
		for i := range count {
			if _, err := repository.Enqueue(ctx, outbox.Event{
				Type:       "platform.delivery.test.v1",
				Version:    1,
				Source:     "outbox-test",
				Subject:    fmt.Sprintf("event:%02d", i),
				Payload:    json.RawMessage(fmt.Sprintf(`{"sequence":%d}`, i)),
				OccurredAt: time.Now().UTC(),
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("enqueue delivery events: %v", err)
	}
}

func claimConcurrently(
	t *testing.T,
	ctx context.Context,
	repository *outbox.DeliveryRepository,
	claimAt time.Time,
	lockTimeout time.Duration,
) map[string]claimedEvent {
	t.Helper()

	const workerCount = 4
	start := make(chan struct{})
	results := make(chan claimResult, workerCount)
	var workers sync.WaitGroup

	for index := range workerCount {
		workerID := fmt.Sprintf("worker-%d", index+1)
		workers.Add(1)
		go func() {
			defer workers.Done()
			<-start

			events, err := repository.ClaimBatch(ctx, outbox.ClaimRequest{
				WorkerID:    workerID,
				Limit:       3,
				Now:         claimAt,
				LockTimeout: lockTimeout,
				MaxAttempts: 3,
			})
			results <- claimResult{
				events:   events,
				workerID: workerID,
				err:      err,
			}
		}()
	}

	close(start)
	workers.Wait()
	close(results)

	claims := make(map[string]claimedEvent)
	for result := range results {
		if result.err != nil {
			t.Fatalf("%s claim: %v", result.workerID, result.err)
		}
		if len(result.events) != 3 {
			t.Errorf(
				"%s claim count = %d, want 3",
				result.workerID,
				len(result.events),
			)
		}
		for _, event := range result.events {
			if previous, exists := claims[event.ID]; exists {
				t.Fatalf(
					"event %s claimed by both %s and %s",
					event.ID,
					previous.workerID,
					result.workerID,
				)
			}
			if event.Status != outbox.StatusProcessing ||
				event.Attempts != 1 ||
				event.LockedBy == nil ||
				*event.LockedBy != result.workerID {
				t.Errorf("%s claimed event = %+v", result.workerID, event)
			}
			claims[event.ID] = claimedEvent{
				event:    event,
				workerID: result.workerID,
			}
		}
	}
	return claims
}

func assertFinalDeliveryStates(
	t *testing.T,
	ctx context.Context,
	pool *database.Pool,
) {
	t.Helper()

	rows, err := pool.Query(
		ctx,
		`SELECT status, COUNT(*)
		 FROM shared.outbox_events
		 GROUP BY status
		 ORDER BY status`,
	)
	if err != nil {
		t.Fatalf("query final delivery states: %v", err)
	}
	defer rows.Close()

	counts := make(map[string]int)
	for rows.Next() {
		var (
			status string
			count  int
		)
		if err := rows.Scan(&status, &count); err != nil {
			t.Fatalf("scan final delivery state: %v", err)
		}
		counts[status] = count
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate final delivery states: %v", err)
	}
	if counts[outbox.StatusCompleted] != 11 ||
		counts[outbox.StatusFailed] != 1 ||
		len(counts) != 2 {
		t.Errorf("final delivery states = %v, want completed:11 failed:1", counts)
	}
}
