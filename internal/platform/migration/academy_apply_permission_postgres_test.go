package migration_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
)

func assertAcademyApplyPermission(t *testing.T, ctx context.Context, db *pgx.Conn, present bool) {
	t.Helper()
	var count, grants int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM auth.permissions WHERE permission_key='academy.legacy_enrollment.apply'`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if (count == 1) != present {
		t.Fatalf("Academy apply permission present=%t count=%d", present, count)
	}
	if err := db.QueryRow(ctx, `SELECT count(*) FROM auth.role_permissions rp JOIN auth.permissions p ON p.id=rp.permission_id WHERE p.permission_key='academy.legacy_enrollment.apply'`).Scan(&grants); err != nil {
		t.Fatal(err)
	}
	if grants != 0 {
		t.Fatal("migration silently assigned Academy apply permission")
	}
}
