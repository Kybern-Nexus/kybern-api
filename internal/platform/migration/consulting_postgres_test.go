package migration_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
)

func assertConsultingLeadStorage(t *testing.T, ctx context.Context, database *pgx.Conn, want bool) {
	t.Helper()
	var table, statusIndex, emailIndex, protectFunction, protectTrigger bool
	if err := database.QueryRow(ctx, `SELECT
        to_regclass('consulting.leads') IS NOT NULL,
        to_regclass('consulting.idx_consulting_leads_status_submitted') IS NOT NULL,
        to_regclass('consulting.idx_consulting_leads_normalized_email') IS NOT NULL,
        to_regprocedure('consulting.protect_lead_intake()') IS NOT NULL,
        EXISTS (SELECT 1 FROM pg_trigger WHERE tgname='consulting_leads_protect_intake' AND NOT tgisinternal)`,
	).Scan(&table, &statusIndex, &emailIndex, &protectFunction, &protectTrigger); err != nil {
		t.Fatalf("query Consulting lead storage: %v", err)
	}
	for index, value := range []bool{table, statusIndex, emailIndex, protectFunction, protectTrigger} {
		if value != want {
			t.Fatalf("Consulting storage item %d exists = %t, want %t", index, value, want)
		}
	}
}

func assertConsultingLeadAdministrationStorage(t *testing.T, ctx context.Context, database *pgx.Conn, want bool) {
	t.Helper()
	var statusHistory, assignmentHistory, notes, assignedColumn, permission, immutableFunction bool
	if err := database.QueryRow(ctx, `SELECT
        to_regclass('consulting.lead_status_history') IS NOT NULL,
        to_regclass('consulting.lead_assignment_history') IS NOT NULL,
        to_regclass('consulting.lead_notes') IS NOT NULL,
        EXISTS (SELECT 1 FROM information_schema.columns WHERE table_schema='consulting' AND table_name='leads' AND column_name='assigned_to_user_id'),
        EXISTS (SELECT 1 FROM auth.permissions WHERE permission_key='consulting.lead.manage'),
        to_regprocedure('consulting.prevent_lead_activity_mutation()') IS NOT NULL`,
	).Scan(&statusHistory, &assignmentHistory, &notes, &assignedColumn, &permission, &immutableFunction); err != nil {
		t.Fatalf("query Consulting administration storage: %v", err)
	}
	for index, value := range []bool{statusHistory, assignmentHistory, notes, assignedColumn, permission, immutableFunction} {
		if value != want {
			t.Fatalf("Consulting administration storage item %d exists = %t, want %t", index, value, want)
		}
	}
	if !want {
		return
	}
	var grants int
	if err := database.QueryRow(ctx, `SELECT COUNT(*) FROM auth.role_permissions rp
        JOIN auth.permissions p ON p.id=rp.permission_id WHERE p.permission_key='consulting.lead.manage'`).Scan(&grants); err != nil {
		t.Fatalf("query Consulting administration permission grants: %v", err)
	}
	if grants != 0 {
		t.Fatalf("consulting.lead.manage grants = %d, want 0", grants)
	}
}

func assertConsultingLeadAssigneeListIndex(t *testing.T, ctx context.Context, database *pgx.Conn, optimized bool) {
	t.Helper()
	var oldIndex, optimizedIndex bool
	if err := database.QueryRow(ctx, `SELECT
        to_regclass('consulting.idx_consulting_leads_assignee_updated') IS NOT NULL,
        to_regclass('consulting.idx_consulting_leads_assignee_submitted') IS NOT NULL`,
	).Scan(&oldIndex, &optimizedIndex); err != nil {
		t.Fatalf("query Consulting assignee indexes: %v", err)
	}
	if optimizedIndex != optimized || oldIndex == optimized {
		t.Fatalf("Consulting assignee old/optimized indexes = %t/%t, optimized want %t", oldIndex, optimizedIndex, optimized)
	}
}
