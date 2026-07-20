package outbox_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"github.com/jackc/pgx/v5"
)

const testDatabaseURLEnv = "TEST_DATABASE_URL"

func TestRepositoryEnqueueIsAtomicAgainstPostgreSQL(t *testing.T) {
	if testing.Short() {
		t.Skip("real PostgreSQL validation is disabled in short mode")
	}

	adminURL := os.Getenv(testDatabaseURLEnv)
	if adminURL == "" {
		t.Skipf("%s is not set", testDatabaseURLEnv)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

	testURL := createTestDatabase(t, ctx, adminURL)
	migrateTestDatabase(t, ctx, testURL)

	pool, err := database.Open(ctx, testURL)
	if err != nil {
		t.Fatalf("open test database pool: %v", err)
	}
	t.Cleanup(pool.Close)

	if _, err := pool.Exec(
		ctx,
		`CREATE TABLE academy.outbox_atomicity_probe (
		    id TEXT PRIMARY KEY
		 )`,
	); err != nil {
		t.Fatalf("create business probe table: %v", err)
	}

	correlationID := "11111111-1111-4111-8111-111111111111"
	causationID := "22222222-2222-4222-8222-222222222222"
	occurredAt := time.Now().UTC().Truncate(time.Microsecond)
	event := outbox.Event{
		Type:          "academy.enrollment.created.v1",
		Version:       1,
		Source:        "academy",
		Subject:       "enrollment:committed",
		Payload:       json.RawMessage(`{"enrollment_id":"committed"}`),
		OccurredAt:    occurredAt,
		CorrelationID: &correlationID,
		CausationID:   &causationID,
	}

	var stored outbox.StoredEvent
	err = pool.WithinTransaction(
		ctx,
		func(tx database.Transaction) error {
			if _, err := tx.Exec(
				ctx,
				`INSERT INTO academy.outbox_atomicity_probe (id)
				 VALUES ($1)`,
				"committed",
			); err != nil {
				return err
			}

			var enqueueErr error
			stored, enqueueErr = outbox.NewRepository(tx).Enqueue(ctx, event)
			return enqueueErr
		},
	)
	if err != nil {
		t.Fatalf("commit business state and outbox event: %v", err)
	}
	if stored.ID == "" ||
		stored.Status != outbox.StatusPending ||
		stored.Attempts != 0 {
		t.Errorf("stored event = %+v", stored)
	}

	assertCommittedEvent(
		t,
		ctx,
		pool,
		event,
		stored.ID,
		correlationID,
		causationID,
	)

	rollbackErr := errors.New("reject business operation")
	err = pool.WithinTransaction(
		ctx,
		func(tx database.Transaction) error {
			if _, err := tx.Exec(
				ctx,
				`INSERT INTO academy.outbox_atomicity_probe (id)
				 VALUES ($1)`,
				"rolled-back",
			); err != nil {
				return err
			}
			if _, err := outbox.NewRepository(tx).Enqueue(
				ctx,
				outbox.Event{
					Type:       "academy.enrollment.created.v1",
					Version:    1,
					Source:     "academy",
					Subject:    "enrollment:rolled-back",
					Payload:    json.RawMessage(`{"enrollment_id":"rolled-back"}`),
					OccurredAt: occurredAt,
				},
			); err != nil {
				return err
			}
			return rollbackErr
		},
	)
	if !errors.Is(err, rollbackErr) {
		t.Fatalf("rollback transaction error = %v, want %v", err, rollbackErr)
	}

	assertRolledBackTogether(t, ctx, pool)
}

func createTestDatabase(
	t *testing.T,
	ctx context.Context,
	adminURL string,
) string {
	t.Helper()

	adminConfig, err := pgx.ParseConfig(adminURL)
	if err != nil {
		t.Fatalf("parse %s: %v", testDatabaseURLEnv, err)
	}
	admin, err := pgx.ConnectConfig(ctx, adminConfig)
	if err != nil {
		t.Fatalf("connect to PostgreSQL admin database: %v", err)
	}
	t.Cleanup(func() {
		_ = admin.Close(context.Background())
	})

	databaseName := fmt.Sprintf(
		"kybern_outbox_test_%d",
		time.Now().UnixNano(),
	)
	quotedDatabaseName := pgx.Identifier{databaseName}.Sanitize()
	if _, err := admin.Exec(
		ctx,
		"CREATE DATABASE "+quotedDatabaseName,
	); err != nil {
		t.Fatalf("create isolated outbox database: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(
			context.Background(),
			10*time.Second,
		)
		defer cleanupCancel()

		if _, err := admin.Exec(
			cleanupCtx,
			"DROP DATABASE IF EXISTS "+quotedDatabaseName+" WITH (FORCE)",
		); err != nil {
			t.Errorf("drop isolated outbox database: %v", err)
		}
	})

	parsed, err := url.Parse(adminURL)
	if err != nil {
		t.Fatalf("parse PostgreSQL URL: %v", err)
	}
	if parsed.Scheme != "postgres" && parsed.Scheme != "postgresql" {
		t.Fatalf(
			"%s must use a postgres or postgresql URL",
			testDatabaseURLEnv,
		)
	}
	parsed.Path = "/" + databaseName
	parsed.RawPath = ""
	return parsed.String()
}

func migrateTestDatabase(
	t *testing.T,
	ctx context.Context,
	databaseURL string,
) {
	t.Helper()

	engine, err := migration.New(databaseURL, migrations.Files)
	if err != nil {
		t.Fatalf("create migration engine: %v", err)
	}
	t.Cleanup(func() {
		if err := engine.Close(); err != nil {
			t.Errorf("close migration engine: %v", err)
		}
	})

	state, err := engine.Run(ctx, migration.Command{
		Direction: migration.DirectionUp,
	})
	if err != nil {
		t.Fatalf("migrate isolated outbox database: %v", err)
	}
	if state.Version != 1 || state.Dirty || state.Empty {
		t.Fatalf("migration state = %+v, want clean version 1", state)
	}
}

func assertCommittedEvent(
	t *testing.T,
	ctx context.Context,
	pool *database.Pool,
	event outbox.Event,
	eventID string,
	correlationID string,
	causationID string,
) {
	t.Helper()

	var (
		businessID        string
		eventType         string
		eventVersion      int
		source            string
		subject           string
		payload           []byte
		status            string
		attempts          int
		storedOccurredAt  time.Time
		storedCorrelation string
		storedCausation   string
	)
	err := pool.QueryRow(
		ctx,
		`SELECT
		    probe.id,
		    event.event_type,
		    event.event_version,
		    event.source,
		    event.subject,
		    event.payload,
		    event.status,
		    event.attempts,
		    event.occurred_at,
		    event.correlation_id::text,
		    event.causation_id::text
		 FROM academy.outbox_atomicity_probe AS probe
		 JOIN shared.outbox_events AS event
		   ON event.subject = 'enrollment:' || probe.id
		 WHERE probe.id = $1
		   AND event.id = $2::uuid`,
		"committed",
		eventID,
	).Scan(
		&businessID,
		&eventType,
		&eventVersion,
		&source,
		&subject,
		&payload,
		&status,
		&attempts,
		&storedOccurredAt,
		&storedCorrelation,
		&storedCausation,
	)
	if err != nil {
		t.Fatalf("query committed business state and event: %v", err)
	}

	if businessID != "committed" ||
		eventType != event.Type ||
		eventVersion != event.Version ||
		source != event.Source ||
		subject != event.Subject ||
		status != outbox.StatusPending ||
		attempts != 0 ||
		!storedOccurredAt.Equal(event.OccurredAt) ||
		storedCorrelation != correlationID ||
		storedCausation != causationID ||
		!jsonEqual(payload, event.Payload) {
		t.Errorf(
			"committed business/event values do not match: "+
				"%q %q %d %q %q %s %q %d %v %q %q",
			businessID,
			eventType,
			eventVersion,
			source,
			subject,
			payload,
			status,
			attempts,
			storedOccurredAt,
			storedCorrelation,
			storedCausation,
		)
	}
}

func assertRolledBackTogether(
	t *testing.T,
	ctx context.Context,
	pool *database.Pool,
) {
	t.Helper()

	var businessCount int
	if err := pool.QueryRow(
		ctx,
		`SELECT COUNT(*)
		 FROM academy.outbox_atomicity_probe
		 WHERE id = 'rolled-back'`,
	).Scan(&businessCount); err != nil {
		t.Fatalf("count rolled-back business rows: %v", err)
	}

	var eventCount int
	if err := pool.QueryRow(
		ctx,
		`SELECT COUNT(*)
		 FROM shared.outbox_events
		 WHERE subject = 'enrollment:rolled-back'`,
	).Scan(&eventCount); err != nil {
		t.Fatalf("count rolled-back outbox events: %v", err)
	}

	if businessCount != 0 || eventCount != 0 {
		t.Errorf(
			"rolled-back row counts = business:%d event:%d, want 0/0",
			businessCount,
			eventCount,
		)
	}
}

func jsonEqual(left []byte, right []byte) bool {
	var leftValue any
	if err := json.Unmarshal(left, &leftValue); err != nil {
		return false
	}
	var rightValue any
	if err := json.Unmarshal(right, &rightValue); err != nil {
		return false
	}
	return reflect.DeepEqual(leftValue, rightValue)
}
