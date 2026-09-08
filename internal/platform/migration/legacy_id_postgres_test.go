package migration_test

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func assertLegacyIDMappingStorage(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
	want bool,
) {
	t.Helper()
	var table, targetIndex, runIndex, function, trigger bool
	err := database.QueryRow(ctx, `
		SELECT
			to_regclass('shared.legacy_id_mappings') IS NOT NULL,
			to_regclass('shared.idx_legacy_id_mappings_target') IS NOT NULL,
			to_regclass('shared.idx_legacy_id_mappings_run') IS NOT NULL,
			to_regprocedure('shared.prevent_legacy_id_mapping_mutation()') IS NOT NULL,
			EXISTS (
				SELECT 1 FROM information_schema.triggers
				WHERE trigger_schema='shared'
					AND event_object_table='legacy_id_mappings'
					AND trigger_name='trg_legacy_id_mappings_immutable'
			)`,
	).Scan(&table, &targetIndex, &runIndex, &function, &trigger)
	if err != nil {
		t.Fatalf("query legacy-ID mapping storage: %v", err)
	}
	if table != want || targetIndex != want || runIndex != want || function != want || trigger != want {
		t.Fatalf(
			"legacy-ID mapping storage exists = table:%t target_index:%t run_index:%t function:%t trigger:%t, want %t",
			table, targetIndex, runIndex, function, trigger, want,
		)
	}
	if !want {
		return
	}

	_, err = database.Exec(ctx, `INSERT INTO shared.legacy_id_mappings (
		source_system,source_entity_type,source_id,target_entity_type,
		target_id,mapping_method,created_by_run_id
	) VALUES ('Kybern V1','users','1','auth.users',
		'11111111-1111-4111-8111-111111111111','generated',
		'22222222-2222-4222-8222-222222222222')`)
	assertLegacyIDPostgreSQLCode(t, err, "23514", "invalid source-system format")

	_, err = database.Exec(ctx, `INSERT INTO shared.legacy_id_mappings (
		source_system,source_entity_type,source_id,target_entity_type,
		target_id,mapping_method,created_by_run_id
	) VALUES ('kybern_v1','users','learner@example.com','auth.users',
		'11111111-1111-4111-8111-111111111111','generated',
		'22222222-2222-4222-8222-222222222222')`)
	assertLegacyIDPostgreSQLCode(t, err, "23514", "personal data used as source ID")
}

func assertLegacyIDPostgreSQLCode(
	t *testing.T,
	err error,
	want string,
	context string,
) {
	t.Helper()
	var postgresError *pgconn.PgError
	if !errors.As(err, &postgresError) || postgresError.Code != want {
		t.Fatalf("%s error = %v, want PostgreSQL code %s", context, err, want)
	}
}
