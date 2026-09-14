package migration_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
)

func assertWorkforceImportStorage(t *testing.T, ctx context.Context, db *pgx.Conn, want bool) {
	t.Helper()
	var members, arms, permission bool
	if err := db.QueryRow(ctx, `SELECT to_regclass('workforce.legacy_import_receipts') IS NOT NULL,to_regclass('workforce.legacy_arm_import_receipts') IS NOT NULL,EXISTS(SELECT 1 FROM auth.permissions WHERE permission_key='workforce.legacy_import.apply')`).Scan(&members, &arms, &permission); err != nil {
		t.Fatal(err)
	}
	if members != want || arms != want || permission != want {
		t.Fatalf("workforce receipt storage: %t %t %t want %t", members, arms, permission, want)
	}
	if want {
		var grants int
		if err := db.QueryRow(ctx, `SELECT count(*) FROM auth.role_permissions rp JOIN auth.permissions p ON p.id=rp.permission_id WHERE p.permission_key='workforce.legacy_import.apply'`).Scan(&grants); err != nil {
			t.Fatal(err)
		}
		if grants != 0 {
			t.Fatal("migration granted import permission automatically")
		}
	}
}
