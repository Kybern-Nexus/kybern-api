package migration_test

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const testDatabaseURLEnv = "TEST_DATABASE_URL"

func TestMigrationsAgainstPostgreSQL(t *testing.T) {
	if testing.Short() {
		t.Skip("real PostgreSQL validation is disabled in short mode")
	}

	adminURL := os.Getenv(testDatabaseURLEnv)
	if adminURL == "" {
		t.Skipf("%s is not set", testDatabaseURLEnv)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()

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
		"kybern_migration_test_%d",
		time.Now().UnixNano(),
	)
	quotedDatabaseName := pgx.Identifier{databaseName}.Sanitize()
	if _, err := admin.Exec(
		ctx,
		"CREATE DATABASE "+quotedDatabaseName,
	); err != nil {
		t.Fatalf("create isolated migration database: %v", err)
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
			t.Errorf("drop isolated migration database: %v", err)
		}
	})

	testURL := temporaryDatabaseURL(t, adminURL, databaseName)
	testConfig, err := pgx.ParseConfig(testURL)
	if err != nil {
		t.Fatalf("parse isolated migration database URL: %v", err)
	}
	engine, err := migration.New(testURL, migrations.Files)
	if err != nil {
		t.Fatalf("create migration engine: %v", err)
	}
	t.Cleanup(func() {
		if err := engine.Close(); err != nil {
			t.Errorf("close migration engine: %v", err)
		}
	})

	assertState(t, runMigration(t, ctx, engine, migration.Command{
		Direction: migration.DirectionVersion,
	}), migration.State{Empty: true})

	assertState(t, runMigration(t, ctx, engine, migration.Command{
		Direction: migration.DirectionUp,
	}), migration.State{Version: 1})

	database, err := pgx.ConnectConfig(ctx, testConfig)
	if err != nil {
		t.Fatalf("connect to isolated migration database: %v", err)
	}
	t.Cleanup(func() {
		_ = database.Close(context.Background())
	})

	assertSchemas(t, ctx, database)
	assertOutboxTable(t, ctx, database)
	assertOutboxConstraints(t, ctx, database)

	assertState(t, runMigration(t, ctx, engine, migration.Command{
		Direction: migration.DirectionUp,
	}), migration.State{Version: 1})

	assertState(t, runMigration(t, ctx, engine, migration.Command{
		Direction: migration.DirectionDown,
		Steps:     1,
	}), migration.State{Empty: true})
	assertRolledBack(t, ctx, database)

	assertState(t, runMigration(t, ctx, engine, migration.Command{
		Direction: migration.DirectionUp,
	}), migration.State{Version: 1})
	assertSchemas(t, ctx, database)
	assertOutboxTable(t, ctx, database)
}

func temporaryDatabaseURL(
	t *testing.T,
	adminURL string,
	databaseName string,
) string {
	t.Helper()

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

func runMigration(
	t *testing.T,
	ctx context.Context,
	engine *migration.Engine,
	command migration.Command,
) migration.State {
	t.Helper()

	state, err := engine.Run(ctx, command)
	if err != nil {
		t.Fatalf("run %s migration: %v", command.Direction, err)
	}
	return state
}

func assertState(
	t *testing.T,
	got migration.State,
	want migration.State,
) {
	t.Helper()

	if got != want {
		t.Fatalf("migration state = %+v, want %+v", got, want)
	}
}

func assertSchemas(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
) {
	t.Helper()

	want := []string{
		"academy",
		"admin",
		"auth",
		"billing",
		"consulting",
		"content",
		"shared",
	}
	rows, err := database.Query(
		ctx,
		`SELECT schema_name
		 FROM information_schema.schemata
		 WHERE schema_name = ANY($1)
		 ORDER BY schema_name`,
		want,
	)
	if err != nil {
		t.Fatalf("query domain schemas: %v", err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("collect domain schemas: %v", err)
	}
	if !slices.Equal(got, want) {
		t.Errorf("domain schemas = %v, want %v", got, want)
	}
}

func assertOutboxTable(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
) {
	t.Helper()

	var columnCount int
	if err := database.QueryRow(
		ctx,
		`SELECT COUNT(*)
		 FROM information_schema.columns
		 WHERE table_schema = 'shared'
		   AND table_name = 'outbox_events'`,
	).Scan(&columnCount); err != nil {
		t.Fatalf("count outbox columns: %v", err)
	}
	if columnCount != 16 {
		t.Errorf("outbox column count = %d, want 16", columnCount)
	}

	rows, err := database.Query(
		ctx,
		`SELECT indexname
		 FROM pg_indexes
		 WHERE schemaname = 'shared'
		   AND tablename = 'outbox_events'
		 ORDER BY indexname`,
	)
	if err != nil {
		t.Fatalf("query outbox indexes: %v", err)
	}
	gotIndexes, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("collect outbox indexes: %v", err)
	}
	wantIndexes := []string{
		"idx_outbox_events_failed",
		"idx_outbox_events_pending",
		"outbox_events_pkey",
	}
	if !slices.Equal(gotIndexes, wantIndexes) {
		t.Errorf("outbox indexes = %v, want %v", gotIndexes, wantIndexes)
	}
}

func assertOutboxConstraints(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
) {
	t.Helper()

	var (
		id       string
		status   string
		attempts int
	)
	err := database.QueryRow(
		ctx,
		`INSERT INTO shared.outbox_events (
		    event_type,
		    event_version,
		    source,
		    subject,
		    payload,
		    occurred_at
		 ) VALUES ($1, $2, $3, $4, $5::jsonb, NOW())
		 RETURNING id::text, status, attempts`,
		"platform.migration.validated",
		1,
		"migration-test",
		"fnd-004",
		`{"validated":true}`,
	).Scan(&id, &status, &attempts)
	if err != nil {
		t.Fatalf("insert valid outbox event: %v", err)
	}
	if id == "" || status != "pending" || attempts != 0 {
		t.Errorf(
			"outbox defaults = id:%q status:%q attempts:%d",
			id,
			status,
			attempts,
		)
	}

	_, err = database.Exec(
		ctx,
		`INSERT INTO shared.outbox_events (
		    event_type,
		    event_version,
		    source,
		    subject,
		    payload,
		    status,
		    occurred_at
		 ) VALUES ($1, $2, $3, $4, $5::jsonb, $6, NOW())`,
		"platform.migration.invalid",
		1,
		"migration-test",
		"fnd-004",
		`{}`,
		"unknown",
	)
	var pgError *pgconn.PgError
	if !errors.As(err, &pgError) || pgError.Code != "23514" {
		t.Errorf("invalid outbox status error = %v, want check violation", err)
	}
}

func assertRolledBack(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
) {
	t.Helper()

	var domainSchemaCount int
	if err := database.QueryRow(
		ctx,
		`SELECT COUNT(*)
		 FROM information_schema.schemata
		 WHERE schema_name = ANY($1)`,
		[]string{
			"academy",
			"admin",
			"auth",
			"billing",
			"consulting",
			"content",
			"shared",
		},
	).Scan(&domainSchemaCount); err != nil {
		t.Fatalf("count domain schemas after rollback: %v", err)
	}
	if domainSchemaCount != 0 {
		t.Errorf(
			"domain schema count after rollback = %d, want 0",
			domainSchemaCount,
		)
	}

	var outboxTable *string
	if err := database.QueryRow(
		ctx,
		"SELECT to_regclass('shared.outbox_events')::text",
	).Scan(&outboxTable); err != nil {
		t.Fatalf("inspect outbox table after rollback: %v", err)
	}
	if outboxTable != nil {
		t.Errorf("outbox table after rollback = %q, want absent", *outboxTable)
	}
}
