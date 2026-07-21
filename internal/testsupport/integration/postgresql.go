package integration

import (
	"context"
	"fmt"
	"io/fs"
	"net/url"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
	"github.com/jackc/pgx/v5"
)

const infrastructureOperationTimeout = 10 * time.Second

// PostgreSQL owns one temporary database in the configured test service.
type PostgreSQL struct {
	databaseURL  string
	databaseName string
}

// PostgreSQLOption customizes an isolated PostgreSQL test database.
type PostgreSQLOption func(*postgresqlConfig)

type postgresqlConfig struct {
	migrationFiles fs.FS
}

// WithMigrations applies the supplied migrations before the harness returns.
func WithMigrations(files fs.FS) PostgreSQLOption {
	return func(config *postgresqlConfig) {
		config.migrationFiles = files
	}
}

// NewPostgreSQL creates a unique database and registers automatic cleanup.
func NewPostgreSQL(
	t testing.TB,
	options ...PostgreSQLOption,
) *PostgreSQL {
	t.Helper()

	config := postgresqlConfig{}
	for _, option := range options {
		option(&config)
	}

	adminURL := requireServiceURL(t, DatabaseURLEnv)
	adminConfig, err := pgx.ParseConfig(adminURL)
	if err != nil {
		t.Fatalf("parse %s: %v", DatabaseURLEnv, err)
	}

	operationCtx, cancel := context.WithTimeout(
		context.Background(),
		infrastructureOperationTimeout,
	)
	defer cancel()

	admin, err := pgx.ConnectConfig(operationCtx, adminConfig)
	if err != nil {
		t.Fatalf("connect to PostgreSQL test service: %v", err)
	}
	t.Cleanup(func() {
		_ = admin.Close(context.Background())
	})

	databaseName := "kybern_test_" + uniqueIdentifier()
	quotedDatabaseName := pgx.Identifier{databaseName}.Sanitize()
	if _, err := admin.Exec(
		operationCtx,
		"CREATE DATABASE "+quotedDatabaseName,
	); err != nil {
		t.Fatalf("create isolated PostgreSQL database: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(
			context.Background(),
			infrastructureOperationTimeout,
		)
		defer cleanupCancel()

		if _, err := admin.Exec(
			cleanupCtx,
			"DROP DATABASE IF EXISTS "+quotedDatabaseName+" WITH (FORCE)",
		); err != nil {
			t.Errorf(
				"drop isolated PostgreSQL database %s: %v",
				databaseName,
				err,
			)
		}
	})

	testURL, err := deriveDatabaseURL(adminURL, databaseName)
	if err != nil {
		t.Fatalf("derive isolated PostgreSQL URL: %v", err)
	}
	harness := &PostgreSQL{
		databaseURL:  testURL,
		databaseName: databaseName,
	}
	t.Logf("PostgreSQL integration database: %s", databaseName)

	if config.migrationFiles != nil {
		applyMigrations(t, harness.databaseURL, config.migrationFiles)
	}
	return harness
}

func deriveDatabaseURL(adminURL string, databaseName string) (string, error) {
	parsed, err := url.Parse(adminURL)
	if err != nil {
		return "", fmt.Errorf("parse PostgreSQL URL: %w", err)
	}
	if parsed.Scheme != "postgres" && parsed.Scheme != "postgresql" {
		return "", fmt.Errorf(
			"%s must use a postgres or postgresql URL",
			DatabaseURLEnv,
		)
	}
	parsed.Path = "/" + databaseName
	parsed.RawPath = ""
	return parsed.String(), nil
}

// URL returns the connection URL for the isolated database.
func (postgres *PostgreSQL) URL() string {
	if postgres == nil {
		return ""
	}
	return postgres.databaseURL
}

// Name returns the isolated database name used for diagnostics.
func (postgres *PostgreSQL) Name() string {
	if postgres == nil {
		return ""
	}
	return postgres.databaseName
}

// OpenPool opens an application database pool and registers automatic cleanup.
func (postgres *PostgreSQL) OpenPool(t testing.TB) *database.Pool {
	t.Helper()

	ctx, cancel := context.WithTimeout(
		context.Background(),
		infrastructureOperationTimeout,
	)
	defer cancel()

	pool, err := database.Open(ctx, postgres.URL())
	if err != nil {
		t.Fatalf("open isolated PostgreSQL pool: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

func applyMigrations(t testing.TB, databaseURL string, files fs.FS) {
	t.Helper()

	engine, err := migration.New(databaseURL, files)
	if err != nil {
		t.Fatalf("create migration engine for isolated database: %v", err)
	}
	defer func() {
		if err := engine.Close(); err != nil {
			t.Errorf("close isolated database migration engine: %v", err)
		}
	}()

	ctx, cancel := context.WithTimeout(
		context.Background(),
		infrastructureOperationTimeout,
	)
	defer cancel()
	state, err := engine.Run(ctx, migration.Command{
		Direction: migration.DirectionUp,
	})
	if err != nil {
		t.Fatalf("migrate isolated PostgreSQL database: %v", err)
	}
	if state.Empty || state.Dirty || state.Version == 0 {
		t.Fatalf("isolated database migration state is not clean: %+v", state)
	}
}
