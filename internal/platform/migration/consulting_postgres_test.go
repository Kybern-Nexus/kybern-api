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
