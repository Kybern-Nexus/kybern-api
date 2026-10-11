package migration_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
)

func assertStudentAccessPermission(t *testing.T, ctx context.Context, db *pgx.Conn, present bool) {
	t.Helper()
	var count, grants int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM auth.permissions WHERE permission_key='identity.legacy_student_access.apply'`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if (count == 1) != present {
		t.Fatal("student access permission presence", count, present)
	}
	if err := db.QueryRow(ctx, `SELECT count(*) FROM auth.role_permissions rp JOIN auth.permissions p ON p.id=rp.permission_id WHERE p.permission_key='identity.legacy_student_access.apply'`).Scan(&grants); err != nil {
		t.Fatal(err)
	}
	if grants != 0 {
		t.Fatal("migration silently assigned student access permission")
	}
}
