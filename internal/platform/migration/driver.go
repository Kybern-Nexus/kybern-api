package migration

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/golang-migrate/migrate/v4"
	pgxdriver "github.com/golang-migrate/migrate/v4/database/pgx/v5"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	_ "github.com/jackc/pgx/v5/stdlib"
)

func newMigrator(
	databaseURL string,
	migrationFiles fs.FS,
) (*migrate.Migrate, error) {
	if databaseURL == "" {
		return nil, errors.New("DATABASE_URL is required")
	}

	sourceDriver, err := iofs.New(migrationFiles, ".")
	if err != nil {
		return nil, fmt.Errorf("open embedded migrations: %w", err)
	}

	db, err := sql.Open("pgx/v5", databaseURL)
	if err != nil {
		_ = sourceDriver.Close()
		return nil, fmt.Errorf("open PostgreSQL: %w", err)
	}
	// Unpublished application migrations once reused canonical versions 41–43.
	// Never let their version number silently skip the historical schema changes.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := checkCanonicalHistory(ctx, db); err != nil {
		_ = sourceDriver.Close()
		_ = db.Close()
		return nil, err
	}

	databaseDriver, err := pgxdriver.WithInstance(db, &pgxdriver.Config{})
	if err != nil {
		_ = sourceDriver.Close()
		_ = db.Close()
		return nil, fmt.Errorf("initialize PostgreSQL migration driver: %w", err)
	}

	m, err := migrate.NewWithInstance(
		"embedded",
		sourceDriver,
		"pgx5",
		databaseDriver,
	)
	if err != nil {
		_ = sourceDriver.Close()
		_ = databaseDriver.Close()
		return nil, fmt.Errorf("initialize migration engine: %w", err)
	}
	return m, nil
}

func checkCanonicalHistory(ctx context.Context, db *sql.DB) error {
	var exists bool
	if err := db.QueryRowContext(ctx, `SELECT to_regclass('public.schema_migrations') IS NOT NULL`).Scan(&exists); err != nil {
		return fmt.Errorf("inspect migration history: %w", err)
	}
	if !exists {
		return nil
	}
	var version int
	var dirty bool
	err := db.QueryRowContext(ctx, `SELECT version, dirty FROM public.schema_migrations`).Scan(&version, &dirty)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && (version < 41 || dirty)) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect migration version: %w", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT to_regclass('academy.legacy_enrollment_receipts') IS NOT NULL`).Scan(&exists); err != nil {
		return fmt.Errorf("inspect canonical schema: %w", err)
	}
	if !exists {
		return errors.New("migration history conflicts with canonical version 41; stop and follow docs/migration/local-schema-reconciliation.md (do not force a version)")
	}
	return nil
}
