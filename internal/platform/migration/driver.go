package migration

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"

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
