package billing

import (
	"context"
	"errors"
	"fmt"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

type PaymentInitializationDatabase interface {
	database.DBTX
	WithinTransaction(context.Context, func(database.Transaction) error) error
}

type PostgreSQLPaymentInitializationStore struct {
	db PaymentInitializationDatabase
}

func NewPostgreSQLPaymentInitializationStore(db PaymentInitializationDatabase) *PostgreSQLPaymentInitializationStore {
	return &PostgreSQLPaymentInitializationStore{db: db}
}

func NewPostgreSQLPaymentInitializationService(
	db PaymentInitializationDatabase,
	provider PaymentProviderInitializer,
) (*PaymentInitializationService, error) {
	if db == nil {
		return nil, ErrPaymentInitializationUnavailable
	}
	return NewPaymentInitializationService(
		NewPostgreSQLPaymentInitializationStore(db), provider,
		randomBillingIDGenerator{}, utcBillingClock{},
	)
}

func (store *PostgreSQLPaymentInitializationStore) FindPaymentBySubject(
	ctx context.Context,
	purpose PaymentPurpose,
	subjectID SubjectID,
) (Payment, error) {
	if err := store.available(); err != nil {
		return Payment{}, err
	}
	if !purpose.valid() {
		return Payment{}, invalidField("payment_purpose", "is unsupported")
	}
	if err := validateSubjectID(subjectID); err != nil {
		return Payment{}, err
	}
	payment, err := scanPayment(store.db.QueryRow(ctx, `
		SELECT `+paymentProjection+`
		FROM billing.payments
		WHERE purpose = $1 AND subject_id = $2::uuid`, purpose, subjectID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Payment{}, ErrPaymentNotFound
	}
	if err != nil {
		return Payment{}, mapBillingReadError("find payment by subject", err)
	}
	return payment, nil
}

func (store *PostgreSQLPaymentInitializationStore) FindReusableCheckout(
	ctx context.Context,
	paymentID PaymentID,
) (PaymentInitialization, error) {
	if err := store.available(); err != nil {
		return PaymentInitialization{}, err
	}
	if err := validatePaymentID(paymentID); err != nil {
		return PaymentInitialization{}, err
	}
	initialization, err := scanPaymentInitialization(store.db.QueryRow(ctx, reusableCheckoutQuery, paymentID))
	if errors.Is(err, pgx.ErrNoRows) {
		return PaymentInitialization{}, ErrCheckoutNotFound
	}
	if err != nil {
		return PaymentInitialization{}, mapBillingReadError("find reusable checkout", err)
	}
	return initialization, nil
}

func (store *PostgreSQLPaymentInitializationStore) FindNextInstallmentCollection(ctx context.Context, paymentID PaymentID) (Money, error) {
	var cumulative, allocated int64
	err := store.db.QueryRow(ctx, `SELECT installment.cumulative_due_minor,payment.allocated_amount_minor FROM billing.installment_plans plan JOIN billing.payments payment ON payment.id=plan.payment_id JOIN LATERAL (SELECT cumulative_due_minor FROM billing.installments WHERE plan_id=plan.id AND cumulative_due_minor>payment.allocated_amount_minor ORDER BY sequence LIMIT 1) installment ON TRUE WHERE plan.payment_id=$1::uuid AND plan.status='active'`, paymentID).Scan(&cumulative, &allocated)
	if errors.Is(err, pgx.ErrNoRows) {
		return Money{}, ErrPaymentInitializationConflict
	}
	if err != nil {
		return Money{}, mapBillingReadError("find next installment collection", err)
	}
	return Money{MinorUnits: cumulative - allocated, Currency: CurrencyNGN}, nil
}

func (store *PostgreSQLPaymentInitializationStore) SaveInitializedCheckout(
	ctx context.Context,
	initialization PaymentInitialization,
) (PaymentInitialization, error) {
	if err := store.available(); err != nil {
		return PaymentInitialization{}, err
	}
	if err := initialization.Validate(); err != nil {
		return PaymentInitialization{}, err
	}
	var stored PaymentInitialization
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		lockKey := initialization.Payment.Purpose.String() + ":" + string(initialization.Payment.SubjectID)
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, lockKey); err != nil {
			return err
		}

		payment, err := scanPayment(tx.QueryRow(ctx, `
			SELECT `+paymentProjection+`
			FROM billing.payments
			WHERE purpose = $1 AND subject_id = $2::uuid
			FOR UPDATE`, initialization.Payment.Purpose, initialization.Payment.SubjectID))
		if errors.Is(err, pgx.ErrNoRows) {
			payment, err = insertPayment(ctx, tx, initialization.Payment)
		}
		if err != nil {
			return err
		}
		if payment.PayerUserID != initialization.Payment.PayerUserID ||
			payment.Purpose != initialization.Payment.Purpose ||
			payment.SubjectID != initialization.Payment.SubjectID ||
			!payment.AmountDue.Equal(initialization.Payment.AmountDue) ||
			(payment.Status != PaymentStatusPending && payment.Status != PaymentStatusPartiallyPaid) {
			return ErrPaymentInitializationConflict
		}

		existing, err := scanPaymentInitialization(tx.QueryRow(ctx, reusableCheckoutQuery, payment.ID))
		if err == nil {
			stored = existing
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if initialization.Transaction.PaymentID != payment.ID ||
			initialization.Checkout.PaymentID != payment.ID {
			return ErrPaymentInitializationConflict
		}
		remaining, err := payment.RemainingAmount()
		if err != nil {
			return err
		}
		if initialization.Transaction.Amount.Currency != remaining.Currency || initialization.Transaction.Amount.MinorUnits > remaining.MinorUnits {
			return ErrPaymentInitializationConflict
		}
		if initialization.InstallmentPlan != nil {
			if payment.Status != PaymentStatusPending || !payment.AllocatedAmount.IsZero() || initialization.InstallmentPlan.PaymentID != payment.ID {
				return ErrPaymentInitializationConflict
			}
			if err := insertInstallmentPlan(ctx, tx, *initialization.InstallmentPlan, initialization.Installments); err != nil {
				return err
			}
		}
		transaction, err := insertTransaction(ctx, tx, initialization.Transaction)
		if err != nil {
			return err
		}
		checkout, err := insertCheckoutSession(ctx, tx, initialization.Checkout)
		if err != nil {
			return err
		}
		stored = PaymentInitialization{Payment: payment, Transaction: transaction, Checkout: checkout}
		return stored.Validate()
	})
	if err != nil {
		return PaymentInitialization{}, mapBillingWriteError("save initialized checkout", err)
	}
	return stored, nil
}

func insertInstallmentPlan(ctx context.Context, tx database.Transaction, plan InstallmentPlan, installments []Installment) error {
	if _, err := tx.Exec(ctx, `
		INSERT INTO billing.installment_plans (
		    id, payment_id, cohort_starts_at, initial_amount_minor,
		    installment_count, interval_days, grace_days, status,
		    activation_event_id, activated_at, completed_at, created_at, updated_at
		) VALUES ($1::uuid,$2::uuid,$3,$4,$5,$6,$7,$8,$9::uuid,$10,$11,$12,$13)`,
		plan.ID, plan.PaymentID, plan.CohortStartsAt, plan.InitialAmount.MinorUnits,
		plan.Count, plan.IntervalDays, plan.GraceDays, plan.Status,
		plan.ActivationEventID, plan.ActivatedAt, plan.CompletedAt, plan.CreatedAt, plan.UpdatedAt,
	); err != nil {
		return err
	}
	for _, installment := range installments {
		if _, err := tx.Exec(ctx, `
			INSERT INTO billing.installments (
			    id, plan_id, sequence, amount_due_minor, cumulative_due_minor,
			    due_at, status, paid_at, overdue_at, created_at, updated_at
			) VALUES ($1::uuid,$2::uuid,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
			installment.ID, installment.PlanID, installment.Sequence, installment.AmountDue.MinorUnits,
			installment.CumulativeDueMinor, installment.DueAt, installment.Status,
			installment.PaidAt, installment.OverdueAt, installment.CreatedAt, installment.UpdatedAt,
		); err != nil {
			return err
		}
	}
	return nil
}

const paymentProjection = `
	id::text,
	payer_user_id::text,
	purpose,
	subject_id::text,
	amount_due_minor,
	allocated_amount_minor,
	currency,
	status,
	status_changed_at,
	paid_at,
	cancelled_at,
	cancellation_reason,
	created_at,
	updated_at`

const qualifiedPaymentProjection = `
	payment.id::text,
	payment.payer_user_id::text,
	payment.purpose,
	payment.subject_id::text,
	payment.amount_due_minor,
	payment.allocated_amount_minor,
	payment.currency,
	payment.status,
	payment.status_changed_at,
	payment.paid_at,
	payment.cancelled_at,
	payment.cancellation_reason,
	payment.created_at,
	payment.updated_at`

const qualifiedTransactionProjection = `
	transaction.id::text,
	transaction.payment_id::text,
	transaction.provider,
	transaction.provider_reference,
	transaction.provider_transaction_id,
	transaction.channel,
	transaction.amount_minor,
	transaction.fee_minor,
	transaction.currency,
	transaction.status,
	transaction.status_changed_at,
	transaction.succeeded_at,
	transaction.failed_at,
	transaction.failure_code,
	transaction.created_at,
	transaction.updated_at`

const qualifiedCheckoutProjection = `
	checkout.payment_id::text,
	checkout.transaction_id::text,
	checkout.provider,
	checkout.authorization_url,
	checkout.access_code,
	checkout.status,
	checkout.consumed_at,
	checkout.invalidated_at,
	checkout.created_at,
	checkout.updated_at`

const reusableCheckoutQuery = `
	SELECT ` + qualifiedPaymentProjection + `,` + qualifiedTransactionProjection + `,` + qualifiedCheckoutProjection + `
	FROM billing.checkout_sessions AS checkout
	JOIN billing.transactions AS transaction ON transaction.id = checkout.transaction_id
	JOIN billing.payments AS payment ON payment.id = checkout.payment_id
	WHERE checkout.payment_id = $1::uuid
	  AND checkout.status = 'active'
	  AND transaction.status = 'pending'`

func insertPayment(ctx context.Context, tx database.Transaction, payment Payment) (Payment, error) {
	return scanPayment(tx.QueryRow(ctx, `
		INSERT INTO billing.payments (
		    id, payer_user_id, purpose, subject_id, amount_due_minor,
		    allocated_amount_minor, currency, status, status_changed_at,
		    paid_at, cancelled_at, cancellation_reason, created_at, updated_at
		) VALUES (
		    $1::uuid, $2::uuid, $3, $4::uuid, $5,
		    $6, $7, $8, $9, $10, $11, $12, $13, $14
		)
		RETURNING `+paymentProjection,
		payment.ID, payment.PayerUserID, payment.Purpose, payment.SubjectID,
		payment.AmountDue.MinorUnits, payment.AllocatedAmount.MinorUnits,
		payment.AmountDue.Currency, payment.Status, payment.StatusChangedAt,
		payment.PaidAt, payment.CancelledAt, payment.CancellationReason,
		payment.CreatedAt, payment.UpdatedAt))
}

func insertTransaction(ctx context.Context, tx database.Transaction, transaction Transaction) (Transaction, error) {
	return scanTransaction(tx.QueryRow(ctx, `
		INSERT INTO billing.transactions (
		    id, payment_id, provider, provider_reference,
		    provider_transaction_id, channel, amount_minor, fee_minor,
		    currency, status, status_changed_at, succeeded_at, failed_at,
		    failure_code, created_at, updated_at
		) VALUES (
		    $1::uuid, $2::uuid, $3, $4, $5, $6, $7, $8,
		    $9, $10, $11, $12, $13, $14, $15, $16
		)
		RETURNING
		    id::text, payment_id::text, provider, provider_reference,
		    provider_transaction_id, channel, amount_minor, fee_minor,
		    currency, status, status_changed_at, succeeded_at, failed_at,
		    failure_code, created_at, updated_at`,
		transaction.ID, transaction.PaymentID, transaction.Provider,
		transaction.ProviderReference, nullIfEmpty(transaction.ProviderTransactionID),
		nullIfEmpty(transaction.Channel), transaction.Amount.MinorUnits,
		transaction.Fee.MinorUnits, transaction.Amount.Currency, transaction.Status,
		transaction.StatusChangedAt, transaction.SucceededAt, transaction.FailedAt,
		nullIfEmpty(transaction.FailureCode), transaction.CreatedAt, transaction.UpdatedAt))
}

func insertCheckoutSession(ctx context.Context, tx database.Transaction, checkout CheckoutSession) (CheckoutSession, error) {
	return scanCheckout(tx.QueryRow(ctx, `
		INSERT INTO billing.checkout_sessions (
		    transaction_id, payment_id, provider, authorization_url,
		    access_code, status, consumed_at, invalidated_at, created_at, updated_at
		) VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7, $8, $9, $10)
		RETURNING payment_id::text, transaction_id::text, provider,
		          authorization_url, access_code, status,
		          consumed_at, invalidated_at, created_at, updated_at`,
		checkout.TransactionID, checkout.PaymentID, checkout.Provider,
		checkout.AuthorizationURL, checkout.AccessCode, checkout.Status,
		checkout.ConsumedAt, checkout.InvalidatedAt, checkout.CreatedAt, checkout.UpdatedAt))
}

type rowScanner interface {
	Scan(...any) error
}

func scanPayment(row rowScanner) (Payment, error) {
	var payment Payment
	var dueMinor, allocatedMinor int64
	var currency Currency
	err := row.Scan(
		&payment.ID, &payment.PayerUserID, &payment.Purpose, &payment.SubjectID,
		&dueMinor, &allocatedMinor, &currency, &payment.Status,
		&payment.StatusChangedAt, &payment.PaidAt, &payment.CancelledAt,
		&payment.CancellationReason, &payment.CreatedAt, &payment.UpdatedAt,
	)
	if err != nil {
		return Payment{}, err
	}
	payment.AmountDue = Money{MinorUnits: dueMinor, Currency: currency}
	payment.AllocatedAmount = Money{MinorUnits: allocatedMinor, Currency: currency}
	if err := payment.Validate(); err != nil {
		return Payment{}, err
	}
	return payment, nil
}

func scanTransaction(row rowScanner) (Transaction, error) {
	var transaction Transaction
	var providerTransactionID, channel, failureCode *string
	var amountMinor, feeMinor int64
	var currency Currency
	err := row.Scan(
		&transaction.ID, &transaction.PaymentID, &transaction.Provider,
		&transaction.ProviderReference, &providerTransactionID, &channel,
		&amountMinor, &feeMinor, &currency, &transaction.Status,
		&transaction.StatusChangedAt, &transaction.SucceededAt, &transaction.FailedAt,
		&failureCode, &transaction.CreatedAt, &transaction.UpdatedAt,
	)
	if err != nil {
		return Transaction{}, err
	}
	transaction.ProviderTransactionID = stringValue(providerTransactionID)
	transaction.Channel = stringValue(channel)
	transaction.FailureCode = stringValue(failureCode)
	transaction.Amount = Money{MinorUnits: amountMinor, Currency: currency}
	transaction.Fee = Money{MinorUnits: feeMinor, Currency: currency}
	if err := transaction.Validate(); err != nil {
		return Transaction{}, err
	}
	return transaction, nil
}

func scanCheckout(row rowScanner) (CheckoutSession, error) {
	var checkout CheckoutSession
	err := row.Scan(
		&checkout.PaymentID, &checkout.TransactionID, &checkout.Provider,
		&checkout.AuthorizationURL, &checkout.AccessCode, &checkout.Status,
		&checkout.ConsumedAt, &checkout.InvalidatedAt,
		&checkout.CreatedAt, &checkout.UpdatedAt,
	)
	if err != nil {
		return CheckoutSession{}, err
	}
	if err := checkout.Validate(); err != nil {
		return CheckoutSession{}, err
	}
	return checkout, nil
}

func scanPaymentInitialization(row rowScanner) (PaymentInitialization, error) {
	var payment Payment
	var dueMinor, allocatedMinor int64
	var paymentCurrency Currency
	var transaction Transaction
	var providerTransactionID, channel, failureCode *string
	var amountMinor, feeMinor int64
	var transactionCurrency Currency
	var checkout CheckoutSession
	err := row.Scan(
		&payment.ID, &payment.PayerUserID, &payment.Purpose, &payment.SubjectID,
		&dueMinor, &allocatedMinor, &paymentCurrency, &payment.Status,
		&payment.StatusChangedAt, &payment.PaidAt, &payment.CancelledAt,
		&payment.CancellationReason, &payment.CreatedAt, &payment.UpdatedAt,
		&transaction.ID, &transaction.PaymentID, &transaction.Provider,
		&transaction.ProviderReference, &providerTransactionID, &channel,
		&amountMinor, &feeMinor, &transactionCurrency, &transaction.Status,
		&transaction.StatusChangedAt, &transaction.SucceededAt, &transaction.FailedAt,
		&failureCode, &transaction.CreatedAt, &transaction.UpdatedAt,
		&checkout.PaymentID, &checkout.TransactionID, &checkout.Provider,
		&checkout.AuthorizationURL, &checkout.AccessCode, &checkout.Status,
		&checkout.ConsumedAt, &checkout.InvalidatedAt,
		&checkout.CreatedAt, &checkout.UpdatedAt,
	)
	if err != nil {
		return PaymentInitialization{}, err
	}
	payment.AmountDue = Money{MinorUnits: dueMinor, Currency: paymentCurrency}
	payment.AllocatedAmount = Money{MinorUnits: allocatedMinor, Currency: paymentCurrency}
	transaction.ProviderTransactionID = stringValue(providerTransactionID)
	transaction.Channel = stringValue(channel)
	transaction.FailureCode = stringValue(failureCode)
	transaction.Amount = Money{MinorUnits: amountMinor, Currency: transactionCurrency}
	transaction.Fee = Money{MinorUnits: feeMinor, Currency: transactionCurrency}
	initialization := PaymentInitialization{Payment: payment, Transaction: transaction, Checkout: checkout}
	if err := initialization.Validate(); err != nil {
		return PaymentInitialization{}, err
	}
	return initialization, nil
}

func (store *PostgreSQLPaymentInitializationStore) available() error {
	if store == nil || store.db == nil {
		return ErrPaymentInitializationUnavailable
	}
	return nil
}

func mapBillingReadError(operation string, err error) error {
	var pgError *pgconn.PgError
	if errors.As(err, &pgError) {
		return fmt.Errorf("%s: %w (PostgreSQL code %s)", operation, ErrPaymentRepositoryFailure, pgError.Code)
	}
	return fmt.Errorf("%s: %w", operation, err)
}

func mapBillingWriteError(operation string, err error) error {
	if errors.Is(err, ErrPaymentInitializationConflict) || errors.Is(err, ErrInvalidModel) ||
		errors.Is(err, ErrInvalidTransition) {
		return err
	}
	var pgError *pgconn.PgError
	if errors.As(err, &pgError) {
		return fmt.Errorf("%s: %w (PostgreSQL code %s)", operation, ErrPaymentRepositoryFailure, pgError.Code)
	}
	return fmt.Errorf("%s: %w", operation, err)
}

func nullIfEmpty(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func stringValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
