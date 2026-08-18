package billing

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type PostgreSQLPaystackWebhookStore struct{ db PaymentInitializationDatabase }

func NewPostgreSQLPaystackWebhookService(db PaymentInitializationDatabase) (*PaystackWebhookService, error) {
	if db == nil {
		return nil, ErrWebhookUnavailable
	}
	return NewPaystackWebhookService(&PostgreSQLPaystackWebhookStore{db: db})
}

func (store *PostgreSQLPaystackWebhookStore) ProcessChargeSuccess(
	ctx context.Context,
	event PaystackWebhookEvent,
) (WebhookProcessingResult, error) {
	if store == nil || store.db == nil {
		return WebhookProcessingResult{}, ErrWebhookUnavailable
	}
	if err := event.Validate(); err != nil || !event.Supported() {
		return WebhookProcessingResult{}, ErrWebhookInvalidPayload
	}
	// PostgreSQL stores timestamptz values with microsecond precision. Normalize
	// the provider timestamp before both persistence and replay comparison so an
	// exact webhook replay cannot conflict only because its RFC3339 value carried
	// finer precision than the database can retain.
	event.PaidAt = event.PaidAt.UTC().Truncate(time.Microsecond)
	var result WebhookProcessingResult
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		transaction, err := scanTransaction(tx.QueryRow(ctx, `
			SELECT id::text, payment_id::text, provider, provider_reference,
			       provider_transaction_id, channel, amount_minor, fee_minor,
			       currency, status, status_changed_at, succeeded_at, failed_at,
			       failure_code, created_at, updated_at
			FROM billing.transactions
			WHERE provider = 'paystack' AND provider_reference = $1
			FOR UPDATE`, event.Reference))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrWebhookTransactionNotFound
		}
		if err != nil {
			return err
		}
		if transaction.Amount != event.Amount || transaction.Provider != PaymentProviderPaystack {
			return ErrWebhookTransactionConflict
		}

		var existingTransactionID string
		err = tx.QueryRow(ctx, `
			SELECT transaction_id::text
			FROM billing.webhook_receipts
			WHERE provider = 'paystack' AND event_type = $1
			  AND provider_transaction_id = $2`, event.Type, event.ProviderTransactionID,
		).Scan(&existingTransactionID)
		if err == nil {
			if existingTransactionID != string(transaction.ID) ||
				transaction.Status != TransactionStatusSucceeded ||
				transaction.ProviderTransactionID != event.ProviderTransactionID ||
				transaction.Channel != event.Channel || transaction.Fee != event.Fee ||
				transaction.SucceededAt == nil || !transaction.SucceededAt.Equal(event.PaidAt) {
				return ErrWebhookTransactionConflict
			}
			result = WebhookProcessingResult{Outcome: "replayed", PaymentID: transaction.PaymentID, TransactionID: transaction.ID}
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}

		if transaction.Status == TransactionStatusSucceeded {
			return ErrWebhookTransactionConflict
		}
		if transaction.Status != TransactionStatusPending {
			return ErrWebhookTransactionConflict
		}

		payment, err := scanPayment(tx.QueryRow(ctx, `
			SELECT `+paymentProjection+`
			FROM billing.payments WHERE id = $1::uuid FOR UPDATE`, transaction.PaymentID))
		if err != nil {
			return err
		}
		if event.PaidAt.Before(transaction.CreatedAt) || event.PaidAt.Before(payment.UpdatedAt) {
			return ErrWebhookTransactionConflict
		}
		if err := transaction.Succeed(event.ProviderTransactionID, event.Channel, event.Amount, event.Fee, event.PaidAt); err != nil {
			return ErrWebhookTransactionConflict
		}
		allocationID := AllocationID(uuid.NewString())
		allocation, err := payment.AllocateTransaction(allocationID, transaction, event.Amount, event.PaidAt)
		if err != nil {
			return ErrWebhookTransactionConflict
		}
		receiptID := ReceiptID(uuid.NewString())
		receipt, err := NewReceipt(receiptID, webhookReceiptNumber(receiptID, event.PaidAt), transaction, event.PaidAt)
		if err != nil {
			return err
		}

		if err := persistSuccessfulTransaction(ctx, tx, transaction); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE billing.checkout_sessions
			SET status = 'consumed', consumed_at = $2, updated_at = $2
			WHERE transaction_id = $1::uuid AND status = 'active'`, transaction.ID, event.PaidAt); err != nil {
			return err
		}
		if err := insertAllocation(ctx, tx, allocation); err != nil {
			return err
		}
		if err := persistAllocatedPayment(ctx, tx, payment); err != nil {
			return err
		}
		if err := insertReceipt(ctx, tx, receipt); err != nil {
			return err
		}
		if err := insertWebhookReceipt(ctx, tx, event, transaction.ID); err != nil {
			return err
		}
		paymentReceived, err := NewPaymentReceivedEvent(payment, transaction, receipt, allocation)
		if err != nil {
			return fmt.Errorf("build payment received event: %w", err)
		}
		if _, err := outbox.NewRepository(tx).Enqueue(ctx, paymentReceived); err != nil {
			return fmt.Errorf("enqueue payment received event: %w", err)
		}
		result = WebhookProcessingResult{Outcome: "processed", PaymentID: payment.ID, TransactionID: transaction.ID}
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrWebhookTransactionNotFound) || errors.Is(err, ErrWebhookTransactionConflict) {
			return WebhookProcessingResult{}, err
		}
		var pgError *pgconn.PgError
		if errors.As(err, &pgError) {
			return WebhookProcessingResult{}, fmt.Errorf(
				"%w (PostgreSQL code %s, constraint %s)",
				ErrWebhookRepositoryFailure, pgError.Code, pgError.ConstraintName,
			)
		}
		return WebhookProcessingResult{}, fmt.Errorf("%w: process charge success", ErrWebhookRepositoryFailure)
	}
	return result, nil
}

func persistSuccessfulTransaction(ctx context.Context, tx database.Transaction, transaction Transaction) error {
	_, err := tx.Exec(ctx, `
		UPDATE billing.transactions SET
		    provider_transaction_id = $2, channel = $3, fee_minor = $4,
		    status = $5, status_changed_at = $6, succeeded_at = $6, updated_at = $6
		WHERE id = $1::uuid`, transaction.ID, transaction.ProviderTransactionID,
		transaction.Channel, transaction.Fee.MinorUnits, transaction.Status, transaction.UpdatedAt)
	return err
}

func insertAllocation(ctx context.Context, tx database.Transaction, allocation Allocation) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO billing.allocations (
		    id, payment_id, transaction_id, amount_minor, currency, allocated_at, created_at
		) VALUES ($1::uuid, $2::uuid, $3::uuid, $4, $5, $6, $6)`, allocation.ID,
		allocation.PaymentID, allocation.TransactionID, allocation.Amount.MinorUnits,
		allocation.Amount.Currency, allocation.AllocatedAt)
	return err
}

func persistAllocatedPayment(ctx context.Context, tx database.Transaction, payment Payment) error {
	_, err := tx.Exec(ctx, `
		UPDATE billing.payments SET
		    allocated_amount_minor = $2, status = $3, status_changed_at = $4,
		    paid_at = $5, updated_at = $6
		WHERE id = $1::uuid`, payment.ID, payment.AllocatedAmount.MinorUnits,
		payment.Status, payment.StatusChangedAt, payment.PaidAt, payment.UpdatedAt)
	return err
}

func insertReceipt(ctx context.Context, tx database.Transaction, receipt Receipt) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO billing.receipts (
		    id, number, payment_id, transaction_id, amount_minor, currency, issued_at, created_at
		) VALUES ($1::uuid, $2, $3::uuid, $4::uuid, $5, $6, $7, $7)`, receipt.ID,
		receipt.Number, receipt.PaymentID, receipt.TransactionID, receipt.Amount.MinorUnits,
		receipt.Amount.Currency, receipt.IssuedAt)
	return err
}

func insertWebhookReceipt(
	ctx context.Context,
	tx database.Transaction,
	event PaystackWebhookEvent,
	transactionID TransactionID,
) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO billing.webhook_receipts (
		    provider, event_type, provider_transaction_id, transaction_id,
		    payload_sha256, received_at, processed_at
		) VALUES ('paystack', $1, $2, $3::uuid, $4, $5,
		          GREATEST(clock_timestamp(), $5))`, event.Type,
		event.ProviderTransactionID, transactionID, event.PayloadSHA256[:], event.ReceivedAt)
	return err
}

func webhookReceiptNumber(id ReceiptID, issuedAt time.Time) string {
	compact := strings.ToUpper(strings.ReplaceAll(string(id), "-", ""))
	return fmt.Sprintf("KYN-%d-%s", issuedAt.UTC().Year(), compact[:12])
}
