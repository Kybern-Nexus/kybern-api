package migration_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
)

func assertIdentityImportStorage(t *testing.T, ctx context.Context, db *pgx.Conn, want bool) {
	t.Helper()
	var table, permission bool
	if err := db.QueryRow(ctx, `SELECT to_regclass('auth.legacy_import_receipts') IS NOT NULL,
		EXISTS(SELECT 1 FROM auth.permissions WHERE permission_key='identity.legacy_import.apply')`).Scan(&table, &permission); err != nil {
		t.Fatal(err)
	}
	if table != want || permission != want {
		t.Fatalf("identity import storage=%t permission=%t want=%t", table, permission, want)
	}
}

func assertIdentityRoleImportStorage(t *testing.T, ctx context.Context, db *pgx.Conn, want bool) {
	t.Helper()
	var table, permission bool
	if err := db.QueryRow(ctx, `SELECT to_regclass('auth.legacy_role_import_receipts') IS NOT NULL,
		EXISTS(SELECT 1 FROM auth.permissions WHERE permission_key='identity.legacy_roles.apply')`).Scan(&table, &permission); err != nil {
		t.Fatal(err)
	}
	if table != want || permission != want {
		t.Fatalf("role import storage=%t permission=%t want=%t", table, permission, want)
	}
}
