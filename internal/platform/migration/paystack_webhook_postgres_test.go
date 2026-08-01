package migration_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func assertPaystackWebhookStorage(t *testing.T, ctx context.Context, database *pgx.Conn, want bool) {
	t.Helper()
	var table, index bool
	if err := database.QueryRow(ctx, `
		SELECT to_regclass('billing.webhook_receipts') IS NOT NULL,
		       to_regclass('billing.idx_webhook_receipts_transaction_received') IS NOT NULL`,
	).Scan(&table, &index); err != nil {
		t.Fatalf("query Paystack webhook storage: %v", err)
	}
	if table != want || index != want {
		t.Errorf("Paystack webhook table/index = %t/%t, want %t", table, index, want)
	}
}

func assertPaystackWebhookConstraints(t *testing.T, ctx context.Context, database *pgx.Conn) {
	t.Helper()
	var transactionID string
	if err := database.QueryRow(ctx, `
		SELECT id::text FROM billing.transactions WHERE provider = 'paystack' LIMIT 1`,
	).Scan(&transactionID); err != nil {
		t.Fatalf("find transaction for webhook receipt: %v", err)
	}
	at := billingTestTime().Add(48 * time.Hour)
	_, err := database.Exec(ctx, `
		INSERT INTO billing.webhook_receipts (
		    provider, event_type, provider_transaction_id, transaction_id,
		    payload_sha256, received_at, processed_at
		) VALUES ('paystack', 'charge.success', 'migration-webhook-1', $1::uuid,
		          decode(repeat('00', 32), 'hex'), $2, $2)`, transactionID, at)
	if err != nil {
		t.Fatalf("insert webhook receipt: %v", err)
	}
	_, err = database.Exec(ctx, `
		UPDATE billing.webhook_receipts SET processed_at = $1
		WHERE provider_transaction_id = 'migration-webhook-1'`, at.Add(time.Second))
	assertPostgreSQLCode(t, err, "23514", "mutate immutable webhook receipt")
	_, err = database.Exec(ctx, `
		INSERT INTO billing.webhook_receipts (
		    provider, event_type, provider_transaction_id, transaction_id,
		    payload_sha256, received_at, processed_at
		) VALUES ('paystack', 'charge.success', 'migration-webhook-1', $1::uuid,
		          decode(repeat('11', 32), 'hex'), $2, $2)`, transactionID, at)
	assertPostgreSQLCode(t, err, "23505", "duplicate webhook receipt")
}
