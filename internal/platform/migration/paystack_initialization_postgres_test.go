package migration_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	testCheckoutPaymentID     = "51000000-0000-4000-8000-000000000001"
	testCheckoutTransactionID = "52000000-0000-4000-8000-000000000002"
	testCheckoutPayerID       = "53000000-0000-4000-8000-000000000003"
	testCheckoutSubjectID     = "54000000-0000-4000-8000-000000000004"
)

func assertPaystackInitializationStorage(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
	want bool,
) {
	t.Helper()
	var table, activeIndex, statusIndex, transactionIdentity bool
	if err := database.QueryRow(ctx, `
		SELECT
		    to_regclass('billing.checkout_sessions') IS NOT NULL,
		    to_regclass('billing.uq_checkout_sessions_active_payment') IS NOT NULL,
		    to_regclass('billing.idx_checkout_sessions_status_created') IS NOT NULL,
		    EXISTS (
		        SELECT 1 FROM pg_constraint
		        WHERE connamespace = 'billing'::regnamespace
		          AND conname = 'transactions_id_payment_provider_key'
		    )`,
	).Scan(&table, &activeIndex, &statusIndex, &transactionIdentity); err != nil {
		t.Fatalf("query Paystack initialization storage: %v", err)
	}
	if table != want || activeIndex != want || statusIndex != want || transactionIdentity != want {
		t.Errorf(
			"Paystack initialization storage table/active/status/identity = %t/%t/%t/%t, want %t",
			table, activeIndex, statusIndex, transactionIdentity, want,
		)
	}
}

func assertPaystackInitializationConstraints(t *testing.T, ctx context.Context, database *pgx.Conn) {
	t.Helper()
	at := billingTestTime().Add(24 * time.Hour)
	insertBillingPayment(t, ctx, database, testCheckoutPaymentID, testCheckoutSubjectID, 25_000_000, at)
	insertBillingTransaction(
		t, ctx, database, testCheckoutTransactionID, testCheckoutPaymentID,
		"KYN-CHECKOUT-0001", 25_000_000, at.Add(time.Minute),
	)

	_, err := database.Exec(ctx, `
		INSERT INTO billing.checkout_sessions (
		    transaction_id, payment_id, provider, authorization_url,
		    access_code, created_at, updated_at
		) VALUES ($1::uuid, $2::uuid, 'paystack',
		          'https://checkout.paystack.com/access_001', 'access_001', $3, $3)`,
		testCheckoutTransactionID, testCheckoutPaymentID, at.Add(2*time.Minute),
	)
	if err != nil {
		t.Fatalf("insert Paystack checkout session: %v", err)
	}

	_, err = database.Exec(ctx, `
		UPDATE billing.checkout_sessions
		SET authorization_url = 'https://checkout.paystack.com/replaced'
		WHERE transaction_id = $1::uuid`, testCheckoutTransactionID)
	assertPostgreSQLCode(t, err, "23514", "mutate immutable checkout response")

	_, err = database.Exec(ctx, `
		UPDATE billing.checkout_sessions
		SET status = 'consumed', consumed_at = $2, updated_at = $2
		WHERE transaction_id = $1::uuid`, testCheckoutTransactionID, at.Add(3*time.Minute))
	if err != nil {
		t.Fatalf("consume Paystack checkout session: %v", err)
	}

	_, err = database.Exec(ctx, `
		UPDATE billing.checkout_sessions
		SET status = 'active', consumed_at = NULL, updated_at = $2
		WHERE transaction_id = $1::uuid`, testCheckoutTransactionID, at.Add(4*time.Minute))
	assertPostgreSQLCode(t, err, "23514", "reactivate consumed checkout")

	_, err = database.Exec(ctx, `
		DELETE FROM billing.checkout_sessions
		WHERE transaction_id = $1::uuid`, testCheckoutTransactionID)
	assertPostgreSQLCode(t, err, "23514", "delete checkout history")
}
