package migration_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestV1SchemaManifestAgainstPostgreSQL(t *testing.T) {
	databaseURL := os.Getenv("KYBERN_V1_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("set KYBERN_V1_DATABASE_URL to a disposable database at the pinned V1 migration version")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	database, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		t.Fatalf("connect to materialized V1 database: %v", err)
	}
	defer func() {
		if closeErr := database.Close(context.Background()); closeErr != nil {
			t.Errorf("close materialized V1 database: %v", closeErr)
		}
	}()

	manifestPath := filepath.Join(migrationRepositoryRoot(t), "docs", "migration", "v1-schema-manifest.json")
	manifestData, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatalf("read V1 schema manifest: %v", err)
	}
	var manifest v1SchemaManifest
	if err := json.Unmarshal(manifestData, &manifest); err != nil {
		t.Fatalf("decode V1 schema manifest: %v", err)
	}

	var version int
	var dirty bool
	if err := database.QueryRow(ctx, `SELECT version, dirty FROM public.schema_migrations`).Scan(&version, &dirty); err != nil {
		t.Fatalf("read materialized V1 migration version: %v", err)
	}
	if dirty || version != manifest.MaterializedVersion {
		t.Fatalf("unexpected V1 migration state: version=%d dirty=%t want version=%d dirty=false", version, dirty, manifest.MaterializedVersion)
	}

	rows, err := database.Query(ctx, `
		SELECT table_name, column_name
		FROM information_schema.columns
		WHERE table_schema = 'public'
		  AND table_name <> 'schema_migrations'
		ORDER BY table_name, ordinal_position
	`)
	if err != nil {
		t.Fatalf("query materialized V1 fields: %v", err)
	}
	defer rows.Close()

	actual := make(map[string]struct{})
	for rows.Next() {
		var table, column string
		if err := rows.Scan(&table, &column); err != nil {
			t.Fatalf("scan materialized V1 field: %v", err)
		}
		actual[table+"."+column] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate materialized V1 fields: %v", err)
	}

	expected := make(map[string]struct{})
	for table, columns := range manifest.Tables {
		for _, column := range columns {
			expected[table+"."+column] = struct{}{}
		}
	}
	missing := setDifference(expected, actual)
	extra := setDifference(actual, expected)
	if len(missing) > 0 || len(extra) > 0 {
		t.Fatalf("materialized V1 schema differs from pinned manifest; missing=%v extra=%v", missing, extra)
	}
}
