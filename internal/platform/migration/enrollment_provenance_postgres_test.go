package migration_test

import (
	"context"
	"github.com/jackc/pgx/v5"
	"testing"
)

func assertLegacyEnrollmentProvenance(t *testing.T, ctx context.Context, db *pgx.Conn, want bool) {
	t.Helper()
	var table, binding, immutable bool
	if err := db.QueryRow(ctx, `SELECT to_regclass('academy.legacy_enrollment_receipts') IS NOT NULL,to_regprocedure('academy.enforce_legacy_enrollment_receipt()') IS NOT NULL,to_regprocedure('academy.protect_legacy_enrollment_receipt()') IS NOT NULL`).Scan(&table, &binding, &immutable); err != nil {
		t.Fatal(err)
	}
	if table != want || binding != want || immutable != want {
		t.Fatalf("historical enrollment storage=%t binding=%t immutable=%t, want %t", table, binding, immutable, want)
	}
}
