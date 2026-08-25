package migration_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
)

func assertContentStorage(t *testing.T, ctx context.Context, database *pgx.Conn, want bool) {
	t.Helper()
	var profiles, experiences, education, certifications, skills, projects bool
	var publicIndex, adminIndex, deleteFunction, deleteTrigger, permission, permissionUnassigned bool
	err := database.QueryRow(ctx, `SELECT
        to_regclass('content.public_profiles') IS NOT NULL,
        to_regclass('content.profile_experiences') IS NOT NULL,
        to_regclass('content.profile_education') IS NOT NULL,
        to_regclass('content.profile_certifications') IS NOT NULL,
        to_regclass('content.profile_skills') IS NOT NULL,
        to_regclass('content.projects') IS NOT NULL,
        to_regclass('content.idx_content_projects_public') IS NOT NULL,
        to_regclass('content.idx_content_projects_admin') IS NOT NULL,
        to_regprocedure('content.prevent_project_delete()') IS NOT NULL,
        EXISTS (SELECT 1 FROM pg_trigger WHERE tgname='content_projects_prevent_delete' AND NOT tgisinternal),
        EXISTS (SELECT 1 FROM auth.permissions WHERE permission_key='content.manage'),
        NOT EXISTS (
            SELECT 1 FROM auth.role_permissions rp
            JOIN auth.permissions p ON p.id=rp.permission_id
            WHERE p.permission_key='content.manage'
        )`,
	).Scan(&profiles, &experiences, &education, &certifications, &skills, &projects, &publicIndex, &adminIndex, &deleteFunction, &deleteTrigger, &permission, &permissionUnassigned)
	if err != nil {
		t.Fatalf("query Content storage: %v", err)
	}
	values := []bool{profiles, experiences, education, certifications, skills, projects, publicIndex, adminIndex, deleteFunction, deleteTrigger, permission}
	for index, value := range values {
		if value != want {
			t.Fatalf("Content storage item %d exists = %t, want %t", index, value, want)
		}
	}
	if want && !permissionUnassigned {
		t.Fatal("content.manage migration permission was granted to a role")
	}
	if want {
		assertContentDoesNotReferenceAuth(t, ctx, database)
	}
}

func assertContentDoesNotReferenceAuth(t *testing.T, ctx context.Context, database *pgx.Conn) {
	t.Helper()
	var foreignKeys int
	if err := database.QueryRow(ctx, `
        SELECT COUNT(*)
        FROM pg_constraint fk
        JOIN pg_class source ON source.oid=fk.conrelid
        JOIN pg_namespace source_schema ON source_schema.oid=source.relnamespace
        JOIN pg_class target ON target.oid=fk.confrelid
        JOIN pg_namespace target_schema ON target_schema.oid=target.relnamespace
        WHERE fk.contype='f' AND source_schema.nspname='content' AND target_schema.nspname='auth'`,
	).Scan(&foreignKeys); err != nil {
		t.Fatalf("count Content-to-Identity foreign keys: %v", err)
	}
	if foreignKeys != 0 {
		t.Fatalf("Content-to-Identity foreign key count = %d, want 0", foreignKeys)
	}
}
