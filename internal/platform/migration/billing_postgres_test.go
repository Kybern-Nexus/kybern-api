package migration_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	testBillingPaymentID       = "21000000-0000-4000-8000-000000000001"
	testBillingTransactionID   = "22000000-0000-4000-8000-000000000002"
	testBillingReceiptID       = "23000000-0000-4000-8000-000000000003"
	testBillingAllocationID    = "24000000-0000-4000-8000-000000000004"
	testBillingSecondTxnID     = "25000000-0000-4000-8000-000000000005"
	testBillingSecondAllocID   = "26000000-0000-4000-8000-000000000006"
	testBillingPayerID         = "27000000-0000-4000-8000-000000000007"
	testBillingSubjectID       = "28000000-0000-4000-8000-000000000008"
	testBillingOtherPaymentID  = "29000000-0000-4000-8000-000000000009"
	testBillingOtherSubjectID  = "2a000000-0000-4000-8000-00000000000a"
	testBillingOtherTxnID      = "2b000000-0000-4000-8000-00000000000b"
	testBillingOtherReceiptID  = "2c000000-0000-4000-8000-00000000000c"
	testBillingOtherAllocID    = "2d000000-0000-4000-8000-00000000000d"
	testBillingThirdPaymentID  = "2e000000-0000-4000-8000-00000000000e"
	testBillingThirdSubjectID  = "2f000000-0000-4000-8000-00000000000f"
	testBillingThirdTxnID      = "31000000-0000-4000-8000-000000000010"
	testBillingThirdAllocID    = "32000000-0000-4000-8000-000000000011"
	testBillingConcurrentPayID = "33000000-0000-4000-8000-000000000012"
	testBillingConcurrentSubID = "34000000-0000-4000-8000-000000000013"
	testBillingConcurrentTxnID = "35000000-0000-4000-8000-000000000014"
	testBillingConcurrentAID   = "36000000-0000-4000-8000-000000000015"
	testBillingConcurrentBID   = "37000000-0000-4000-8000-000000000016"
)

var billingTables = []string{"allocations", "payments", "receipts", "transactions"}

func assertBillingStorage(t *testing.T, ctx context.Context, database *pgx.Conn) {
	t.Helper()
	rows, err := database.Query(ctx, `
		SELECT table_name
		FROM information_schema.tables
		WHERE table_schema = 'billing'
		  AND table_type = 'BASE TABLE'
		  AND table_name = ANY($1)
		ORDER BY table_name`, billingTables)
	if err != nil {
		t.Fatalf("query Billing tables: %v", err)
	}
	gotTables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("collect Billing tables: %v", err)
	}
	if !slices.Equal(gotTables, billingTables) {
		t.Errorf("Billing tables = %v, want %v", gotTables, billingTables)
	}

	wantIndexes := []string{
		"idx_allocations_payment_allocated",
		"idx_allocations_transaction_allocated",
		"idx_payments_payer_created",
		"idx_payments_status_created",
		"idx_receipts_payment_issued",
		"idx_transactions_payment_status_created",
		"uq_transactions_provider_transaction",
	}
	rows, err = database.Query(ctx, `
		SELECT indexname
		FROM pg_indexes
		WHERE schemaname = 'billing'
		  AND indexname = ANY($1)
		ORDER BY indexname`, wantIndexes)
	if err != nil {
		t.Fatalf("query Billing indexes: %v", err)
	}
	gotIndexes, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("collect Billing indexes: %v", err)
	}
	if !slices.Equal(gotIndexes, wantIndexes) {
		t.Errorf("Billing indexes = %v, want %v", gotIndexes, wantIndexes)
	}

	wantDeferredTriggers := []string{
		"allocations_aggregate_total_check",
		"payments_allocation_total_check",
	}
	rows, err = database.Query(ctx, `
		SELECT trigger.tgname
		FROM pg_trigger AS trigger
		JOIN pg_class AS relation ON relation.oid = trigger.tgrelid
		JOIN pg_namespace AS namespace ON namespace.oid = relation.relnamespace
		WHERE namespace.nspname = 'billing'
		  AND trigger.tgname = ANY($1)
		  AND trigger.tgdeferrable
		  AND trigger.tginitdeferred
		ORDER BY trigger.tgname`, wantDeferredTriggers)
	if err != nil {
		t.Fatalf("query deferred Billing triggers: %v", err)
	}
	gotTriggers, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("collect deferred Billing triggers: %v", err)
	}
	if !slices.Equal(gotTriggers, wantDeferredTriggers) {
		t.Errorf("deferred Billing triggers = %v, want %v", gotTriggers, wantDeferredTriggers)
	}

	var crossModuleForeignKeys int
	if err := database.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM pg_constraint AS fk_constraint
		JOIN pg_class AS source ON source.oid = fk_constraint.conrelid
		JOIN pg_namespace AS source_namespace ON source_namespace.oid = source.relnamespace
		JOIN pg_class AS target ON target.oid = fk_constraint.confrelid
		JOIN pg_namespace AS target_namespace ON target_namespace.oid = target.relnamespace
		WHERE fk_constraint.contype = 'f'
		  AND source_namespace.nspname = 'billing'
		  AND target_namespace.nspname <> 'billing'`,
	).Scan(&crossModuleForeignKeys); err != nil {
		t.Fatalf("count Billing cross-module foreign keys: %v", err)
	}
	if crossModuleForeignKeys != 0 {
		t.Errorf("Billing cross-module foreign key count = %d, want 0", crossModuleForeignKeys)
	}
}

func assertBillingConstraints(t *testing.T, ctx context.Context, database *pgx.Conn) {
	t.Helper()
	assertBillingValidLifecycle(t, ctx, database)
	assertBillingModelConstraints(t, ctx, database)
	assertBillingLedgerConstraints(t, ctx, database)
	assertBillingConcurrentAllocation(t, ctx, database)
}

func assertBillingValidLifecycle(t *testing.T, ctx context.Context, database *pgx.Conn) {
	t.Helper()
	base := billingTestTime()
	_, err := database.Exec(ctx, `
		INSERT INTO billing.payments (
		    id, payer_user_id, purpose, subject_id,
		    amount_due_minor, currency, status_changed_at, created_at, updated_at
		) VALUES ($1::uuid, $2::uuid, 'academy_enrollment', $3::uuid,
		          25000000, 'NGN', $4, $4, $4)`,
		testBillingPaymentID, testBillingPayerID, testBillingSubjectID, base)
	if err != nil {
		t.Fatalf("insert Billing payment: %v", err)
	}

	_, err = database.Exec(ctx, `
		INSERT INTO billing.transactions (
		    id, payment_id, provider, provider_reference,
		    amount_minor, currency, status_changed_at, created_at, updated_at
		) VALUES ($1::uuid, $2::uuid, 'paystack', 'KYN-BILLING-0001',
		          10000000, 'NGN', $3, $3, $3)`,
		testBillingTransactionID, testBillingPaymentID, base.Add(time.Minute))
	if err != nil {
		t.Fatalf("insert pending Billing transaction: %v", err)
	}

	settledAt := base.Add(2 * time.Minute)
	_, err = database.Exec(ctx, `
		UPDATE billing.transactions
		SET status = 'succeeded', provider_transaction_id = '4099260516',
		    channel = 'card', fee_minor = 150000,
		    status_changed_at = $2, succeeded_at = $2, updated_at = $2
		WHERE id = $1::uuid`, testBillingTransactionID, settledAt)
	if err != nil {
		t.Fatalf("settle Billing transaction: %v", err)
	}

	receiptAt := settledAt.Add(time.Second)
	_, err = database.Exec(ctx, `
		INSERT INTO billing.receipts (
		    id, number, payment_id, transaction_id,
		    amount_minor, currency, issued_at, created_at
		) VALUES ($1::uuid, 'KYN-2026-000001', $2::uuid, $3::uuid,
		          10000000, 'NGN', $4, $4)`,
		testBillingReceiptID, testBillingPaymentID, testBillingTransactionID, receiptAt)
	if err != nil {
		t.Fatalf("insert Billing receipt: %v", err)
	}

	allocatedAt := receiptAt.Add(time.Second)
	requireBillingTransaction(t, ctx, database, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			INSERT INTO billing.allocations (
			    id, payment_id, transaction_id, amount_minor,
			    currency, allocated_at, created_at
			) VALUES ($1::uuid, $2::uuid, $3::uuid, 10000000,
			          'NGN', $4, $4)`,
			testBillingAllocationID, testBillingPaymentID, testBillingTransactionID, allocatedAt); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			UPDATE billing.payments
			SET allocated_amount_minor = 10000000, status = 'partially_paid',
			    status_changed_at = $2, updated_at = $2
			WHERE id = $1::uuid`, testBillingPaymentID, allocatedAt)
		return err
	})

	secondCreatedAt := allocatedAt.Add(time.Minute)
	_, err = database.Exec(ctx, `
		INSERT INTO billing.transactions (
		    id, payment_id, provider, provider_reference,
		    amount_minor, currency, status_changed_at, created_at, updated_at
		) VALUES ($1::uuid, $2::uuid, 'paystack', 'KYN-BILLING-0002',
		          15000000, 'NGN', $3, $3, $3)`,
		testBillingSecondTxnID, testBillingPaymentID, secondCreatedAt)
	if err != nil {
		t.Fatalf("insert second Billing transaction: %v", err)
	}
	secondSettledAt := secondCreatedAt.Add(time.Minute)
	_, err = database.Exec(ctx, `
		UPDATE billing.transactions
		SET status = 'succeeded', provider_transaction_id = '4099260517',
		    channel = 'bank_transfer', fee_minor = 200000,
		    status_changed_at = $2, succeeded_at = $2, updated_at = $2
		WHERE id = $1::uuid`, testBillingSecondTxnID, secondSettledAt)
	if err != nil {
		t.Fatalf("settle second Billing transaction: %v", err)
	}
	paidAt := secondSettledAt.Add(time.Second)
	requireBillingTransaction(t, ctx, database, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			INSERT INTO billing.allocations (
			    id, payment_id, transaction_id, amount_minor,
			    currency, allocated_at, created_at
			) VALUES ($1::uuid, $2::uuid, $3::uuid, 15000000,
			          'NGN', $4, $4)`,
			testBillingSecondAllocID, testBillingPaymentID, testBillingSecondTxnID, paidAt); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			UPDATE billing.payments
			SET allocated_amount_minor = 25000000, status = 'paid',
			    status_changed_at = $2, paid_at = $2, updated_at = $2
			WHERE id = $1::uuid`, testBillingPaymentID, paidAt)
		return err
	})

	var status string
	var allocated int64
	if err := database.QueryRow(ctx, `
		SELECT status, allocated_amount_minor
		FROM billing.payments
		WHERE id = $1::uuid`, testBillingPaymentID).Scan(&status, &allocated); err != nil {
		t.Fatalf("read paid Billing payment: %v", err)
	}
	if status != "paid" || allocated != 25_000_000 {
		t.Errorf("paid Billing payment status/allocated = %q/%d", status, allocated)
	}
}

func assertBillingModelConstraints(t *testing.T, ctx context.Context, database *pgx.Conn) {
	t.Helper()
	base := billingTestTime().Add(time.Hour)
	_, err := database.Exec(ctx, `
		INSERT INTO billing.payments (
		    payer_user_id, purpose, subject_id, amount_due_minor,
		    currency, status_changed_at, created_at, updated_at
		) VALUES ($1::uuid, 'academy_enrollment', $2::uuid, 100,
		          'NGN', $3, $3, $3)`,
		testBillingPayerID, testBillingSubjectID, base)
	assertPostgreSQLCode(t, err, "23505", "duplicate Billing obligation")

	_, err = database.Exec(ctx, `
		INSERT INTO billing.payments (
		    payer_user_id, purpose, subject_id, amount_due_minor,
		    currency, status_changed_at, created_at, updated_at
		) VALUES ($1::uuid, 'academy_enrollment', $2::uuid, 100,
		          'USD', $3, $3, $3)`,
		testBillingPayerID, testBillingOtherSubjectID, base)
	assertPostgreSQLCode(t, err, "23514", "unsupported Billing currency")

	_, err = database.Exec(ctx, `
		UPDATE billing.transactions
		SET channel = 'bank_transfer'
		WHERE id = $1::uuid`, testBillingTransactionID)
	assertPostgreSQLCode(t, err, "23514", "mutate terminal Billing transaction")

	_, err = database.Exec(ctx, `
		UPDATE billing.receipts
		SET number = 'KYN-2026-999999'
		WHERE id = $1::uuid`, testBillingReceiptID)
	assertPostgreSQLCode(t, err, "23514", "mutate immutable Billing receipt")

	_, err = database.Exec(ctx, `
		DELETE FROM billing.allocations
		WHERE id = $1::uuid`, testBillingAllocationID)
	assertPostgreSQLCode(t, err, "23514", "delete immutable Billing allocation")
}

func assertBillingLedgerConstraints(t *testing.T, ctx context.Context, database *pgx.Conn) {
	t.Helper()
	base := billingTestTime().Add(2 * time.Hour)
	insertBillingPayment(t, ctx, database, testBillingOtherPaymentID, testBillingOtherSubjectID, 20_000, base)
	insertBillingTransaction(t, ctx, database, testBillingOtherTxnID, testBillingOtherPaymentID, "KYN-BILLING-OTHER", 10_000, base.Add(time.Minute))

	_, err := database.Exec(ctx, `
		INSERT INTO billing.receipts (
		    id, number, payment_id, transaction_id,
		    amount_minor, currency, issued_at, created_at
		) VALUES ($1::uuid, 'KYN-2026-000002', $2::uuid, $3::uuid,
		          10000, 'NGN', $4, $4)`,
		testBillingOtherReceiptID, testBillingOtherPaymentID, testBillingOtherTxnID, base.Add(2*time.Minute))
	assertPostgreSQLCode(t, err, "23514", "receipt for pending Billing transaction")

	settleBillingTransaction(t, ctx, database, testBillingOtherTxnID, "5099260518", base.Add(2*time.Minute))
	_, err = database.Exec(ctx, `
		INSERT INTO billing.allocations (
		    id, payment_id, transaction_id, amount_minor,
		    currency, allocated_at, created_at
		) VALUES ($1::uuid, $2::uuid, $3::uuid, 11000,
		          'NGN', $4, $4)`,
		testBillingOtherAllocID, testBillingOtherPaymentID, testBillingOtherTxnID, base.Add(3*time.Minute))
	assertPostgreSQLCode(t, err, "23514", "allocation above transaction amount")

	_, err = database.Exec(ctx, `
		UPDATE billing.payments
		SET allocated_amount_minor = 1000, status = 'partially_paid',
		    status_changed_at = $2, updated_at = $2
		WHERE id = $1::uuid`, testBillingOtherPaymentID, base.Add(3*time.Minute))
	assertPostgreSQLCode(t, err, "23514", "payment snapshot without ledger allocation")

	insertBillingPayment(t, ctx, database, testBillingThirdPaymentID, testBillingThirdSubjectID, 20_000, base.Add(10*time.Minute))
	insertBillingTransaction(t, ctx, database, testBillingThirdTxnID, testBillingThirdPaymentID, "KYN-BILLING-THIRD", 10_000, base.Add(11*time.Minute))
	settleBillingTransaction(t, ctx, database, testBillingThirdTxnID, "5099260519", base.Add(12*time.Minute))
	_, err = database.Exec(ctx, `
		INSERT INTO billing.allocations (
		    id, payment_id, transaction_id, amount_minor,
		    currency, allocated_at, created_at
		) VALUES ($1::uuid, $2::uuid, $3::uuid, 1000,
		          'NGN', $4, $4)`,
		testBillingThirdAllocID, testBillingThirdPaymentID, testBillingThirdTxnID, base.Add(13*time.Minute))
	assertPostgreSQLCode(t, err, "23514", "ledger allocation without payment snapshot")
}

func assertBillingConcurrentAllocation(t *testing.T, ctx context.Context, database *pgx.Conn) {
	t.Helper()
	base := billingTestTime().Add(4 * time.Hour)
	insertBillingPayment(
		t, ctx, database,
		testBillingConcurrentPayID, testBillingConcurrentSubID, 10_000, base,
	)
	insertBillingTransaction(
		t, ctx, database,
		testBillingConcurrentTxnID, testBillingConcurrentPayID,
		"KYN-BILLING-CONCURRENT", 10_000, base.Add(time.Minute),
	)
	settleBillingTransaction(
		t, ctx, database,
		testBillingConcurrentTxnID, "5099260520", base.Add(2*time.Minute),
	)

	first, err := pgx.ConnectConfig(ctx, database.Config().Copy())
	if err != nil {
		t.Fatalf("open first concurrent Billing connection: %v", err)
	}
	defer first.Close(context.Background())
	second, err := pgx.ConnectConfig(ctx, database.Config().Copy())
	if err != nil {
		t.Fatalf("open second concurrent Billing connection: %v", err)
	}
	defer second.Close(context.Background())

	type allocationAttempt struct {
		connection   *pgx.Conn
		allocationID string
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	for index, attempt := range []allocationAttempt{
		{connection: first, allocationID: testBillingConcurrentAID},
		{connection: second, allocationID: testBillingConcurrentBID},
	} {
		go func(index int, attempt allocationAttempt) {
			<-start
			results <- runConcurrentBillingAllocation(
				ctx,
				attempt.connection,
				attempt.allocationID,
				base.Add(time.Duration(3+index)*time.Minute),
			)
		}(index, attempt)
	}
	close(start)

	var succeeded, rejected int
	for range 2 {
		err := <-results
		if err == nil {
			succeeded++
			continue
		}
		var pgError *pgconn.PgError
		if errors.As(err, &pgError) && pgError.Code == "23514" {
			rejected++
			continue
		}
		t.Fatalf("concurrent Billing allocation error = %v", err)
	}
	if succeeded != 1 || rejected != 1 {
		t.Fatalf(
			"concurrent allocation outcomes succeeded/rejected = %d/%d, want 1/1",
			succeeded,
			rejected,
		)
	}

	var snapshot, total int64
	if err := database.QueryRow(ctx, `
		SELECT payment.allocated_amount_minor,
		       COALESCE(SUM(allocation.amount_minor), 0)::bigint
		FROM billing.payments AS payment
		LEFT JOIN billing.allocations AS allocation ON allocation.payment_id = payment.id
		WHERE payment.id = $1::uuid
		GROUP BY payment.allocated_amount_minor`, testBillingConcurrentPayID).Scan(&snapshot, &total); err != nil {
		t.Fatalf("read concurrent Billing allocation result: %v", err)
	}
	if snapshot != 6_000 || total != 6_000 {
		t.Errorf(
			"concurrent Billing snapshot/ledger = %d/%d, want 6000/6000",
			snapshot,
			total,
		)
	}
}

func runConcurrentBillingAllocation(
	ctx context.Context,
	database *pgx.Conn,
	allocationID string,
	at time.Time,
) error {
	tx, err := database.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.Background())
	if _, err := tx.Exec(ctx, `
		INSERT INTO billing.allocations (
		    id, payment_id, transaction_id, amount_minor,
		    currency, allocated_at, created_at
		) VALUES ($1::uuid, $2::uuid, $3::uuid, 6000,
		          'NGN', $4, $4)`,
		allocationID, testBillingConcurrentPayID, testBillingConcurrentTxnID, at); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE billing.payments
		SET allocated_amount_minor = 6000,
		    status = 'partially_paid',
		    status_changed_at = CASE
		        WHEN status = 'pending' THEN $2
		        ELSE status_changed_at
		    END,
		    updated_at = $2
		WHERE id = $1::uuid`, testBillingConcurrentPayID, at); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func insertBillingPayment(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
	id string,
	subjectID string,
	amount int64,
	at time.Time,
) {
	t.Helper()
	_, err := database.Exec(ctx, `
		INSERT INTO billing.payments (
		    id, payer_user_id, purpose, subject_id, amount_due_minor,
		    currency, status_changed_at, created_at, updated_at
		) VALUES ($1::uuid, $2::uuid, 'academy_enrollment', $3::uuid, $4,
		          'NGN', $5, $5, $5)`, id, testBillingPayerID, subjectID, amount, at)
	if err != nil {
		t.Fatalf("insert Billing payment %s: %v", id, err)
	}
}

func insertBillingTransaction(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
	id string,
	paymentID string,
	reference string,
	amount int64,
	at time.Time,
) {
	t.Helper()
	_, err := database.Exec(ctx, `
		INSERT INTO billing.transactions (
		    id, payment_id, provider, provider_reference, amount_minor,
		    currency, status_changed_at, created_at, updated_at
		) VALUES ($1::uuid, $2::uuid, 'paystack', $3, $4,
		          'NGN', $5, $5, $5)`, id, paymentID, reference, amount, at)
	if err != nil {
		t.Fatalf("insert Billing transaction %s: %v", id, err)
	}
}

func settleBillingTransaction(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
	id string,
	providerTransactionID string,
	at time.Time,
) {
	t.Helper()
	_, err := database.Exec(ctx, `
		UPDATE billing.transactions
		SET status = 'succeeded', provider_transaction_id = $2,
		    channel = 'card', status_changed_at = $3,
		    succeeded_at = $3, updated_at = $3
		WHERE id = $1::uuid`, id, providerTransactionID, at)
	if err != nil {
		t.Fatalf("settle Billing transaction %s: %v", id, err)
	}
}

func requireBillingTransaction(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
	run func(pgx.Tx) error,
) {
	t.Helper()
	tx, err := database.Begin(ctx)
	if err != nil {
		t.Fatalf("begin Billing transaction: %v", err)
	}
	if err := run(tx); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("run Billing transaction: %v", err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatalf("commit Billing transaction: %v", err)
	}
}

func billingTestTime() time.Time {
	return time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
}

func assertBillingRolledBack(t *testing.T, ctx context.Context, database *pgx.Conn) {
	t.Helper()
	var tableCount int
	if err := database.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM information_schema.tables
		WHERE table_schema = 'billing'
		  AND table_type = 'BASE TABLE'`,
	).Scan(&tableCount); err != nil {
		t.Fatalf("count rolled-back Billing tables: %v", err)
	}
	if tableCount != 0 {
		t.Errorf("Billing table count after rollback = %d, want 0", tableCount)
	}
}
