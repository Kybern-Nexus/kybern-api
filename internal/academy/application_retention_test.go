package academy

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"
)

func TestApplicationAbandonAndRestartLifecycle(t *testing.T) {
	application, _ := newTestPendingApplicationReservation(t)
	draftAt := application.StartedAt
	application.Status = ApplicationStatusDraft
	application.SubmittedAt = nil
	application.UpdatedAt = draftAt
	if err := application.Validate(); err != nil {
		t.Fatalf("draft Validate() error = %v", err)
	}
	abandonedAt := draftAt.Add(30 * 24 * time.Hour)
	if err := application.Abandon(abandonedAt); err != nil {
		t.Fatalf("Abandon() error = %v", err)
	}
	if application.Status != ApplicationStatusAbandoned || application.AbandonedAt == nil {
		t.Fatalf("abandoned application = %+v", application)
	}
	restartedAt := abandonedAt.Add(time.Hour)
	if err := application.Restart(restartedAt); err != nil {
		t.Fatalf("Restart() error = %v", err)
	}
	if application.Status != ApplicationStatusDraft || application.AbandonedAt != nil || !application.UpdatedAt.Equal(restartedAt) {
		t.Fatalf("restarted application = %+v", application)
	}
}

func TestApplicationDraftRetentionRunOnceDrainsBoundedBatches(t *testing.T) {
	store := &applicationDraftRetentionStoreStub{
		abandonCounts: []int{2, 2, 0},
		purgeCounts:   []int{1},
	}
	config := DefaultApplicationDraftRetentionConfig()
	config.BatchSize = 2
	runtime, err := NewApplicationDraftRetentionRuntime(store, slog.Default(), config)
	if err != nil {
		t.Fatalf("NewApplicationDraftRetentionRuntime() error = %v", err)
	}
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	runtime.now = func() time.Time { return now }
	result, err := runtime.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("RunOnce() error = %v", err)
	}
	if result.Abandoned != 4 || result.Purged != 1 || store.abandonCalls != 3 || store.purgeCalls != 1 {
		t.Fatalf("RunOnce() = %+v, calls = %d/%d", result, store.abandonCalls, store.purgeCalls)
	}
	if !store.inactiveBefore.Equal(now.Add(-config.InactiveAfter)) ||
		!store.abandonedBefore.Equal(now.Add(-config.PurgeAfter)) {
		t.Fatalf("retention cutoffs = %s/%s", store.inactiveBefore, store.abandonedBefore)
	}
}

func TestApplicationDraftRetentionValidatesConfigurationAndStoreFailures(t *testing.T) {
	config := DefaultApplicationDraftRetentionConfig()
	config.BatchSize = 101
	if _, err := NewApplicationDraftRetentionRuntime(&applicationDraftRetentionStoreStub{}, slog.Default(), config); !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("invalid config error = %v", err)
	}
	store := &applicationDraftRetentionStoreStub{err: errors.New("database unavailable")}
	runtime, err := NewApplicationDraftRetentionRuntime(store, slog.Default(), DefaultApplicationDraftRetentionConfig())
	if err != nil {
		t.Fatalf("NewApplicationDraftRetentionRuntime() error = %v", err)
	}
	if _, err := runtime.RunOnce(context.Background()); err == nil || !errors.Is(err, store.err) {
		t.Fatalf("RunOnce() error = %v", err)
	}
}

type applicationDraftRetentionStoreStub struct {
	abandonCounts   []int
	purgeCounts     []int
	err             error
	abandonCalls    int
	purgeCalls      int
	inactiveBefore  time.Time
	abandonedBefore time.Time
}

func (stub *applicationDraftRetentionStoreStub) AbandonStaleApplicationDrafts(_ context.Context, cutoff time.Time, _ time.Time, _ int) (int, error) {
	stub.abandonCalls++
	stub.inactiveBefore = cutoff
	if stub.err != nil {
		return 0, stub.err
	}
	if len(stub.abandonCounts) == 0 {
		return 0, nil
	}
	count := stub.abandonCounts[0]
	stub.abandonCounts = stub.abandonCounts[1:]
	return count, nil
}

func (stub *applicationDraftRetentionStoreStub) PurgeAbandonedApplications(_ context.Context, cutoff time.Time, _ time.Time, _ int) (int, error) {
	stub.purgeCalls++
	stub.abandonedBefore = cutoff
	if stub.err != nil {
		return 0, stub.err
	}
	if len(stub.purgeCounts) == 0 {
		return 0, nil
	}
	count := stub.purgeCounts[0]
	stub.purgeCounts = stub.purgeCounts[1:]
	return count, nil
}
