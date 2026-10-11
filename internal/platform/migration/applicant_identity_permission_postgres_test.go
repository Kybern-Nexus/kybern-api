package migration_test

import (
	"context"
	"github.com/jackc/pgx/v5"
	"testing"
)

func assertApplicantIdentityPermission(t *testing.T, ctx context.Context, db *pgx.Conn, present bool) {
	t.Helper()
	var n, grants int
	if err := db.QueryRow(ctx, `SELECT count(*),(SELECT count(*) FROM auth.role_permissions rp JOIN auth.permissions p ON rp.permission_id=p.id WHERE p.permission_key='identity.legacy_applicant.apply') FROM auth.permissions WHERE permission_key='identity.legacy_applicant.apply'`).Scan(&n, &grants); err != nil {
		t.Fatal(err)
	}
	if (n == 1) != present || grants != 0 {
		t.Fatal("applicant identity permission missing or silently granted")
	}
}
