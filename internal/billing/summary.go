package billing

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// PaymentSummary is the learner-safe financial view of one obligation. It
// contains Kybern ledger facts only; provider checkout secrets and raw gateway
// responses never leave Billing.
type PaymentSummary struct {
	Payment      Payment
	Remaining    Money
	Plan         *InstallmentPlan
	Installments []Installment
	Receipts     []Receipt
}

type PaymentSummaryStore interface {
	FindPaymentSummaryBySubject(context.Context, PaymentPurpose, SubjectID) (PaymentSummary, error)
}

type PostgreSQLPaymentSummaryStore struct {
	db PaymentInitializationDatabase
}

func NewPostgreSQLPaymentSummaryStore(db PaymentInitializationDatabase) *PostgreSQLPaymentSummaryStore {
	return &PostgreSQLPaymentSummaryStore{db: db}
}

func (store *PostgreSQLPaymentSummaryStore) FindPaymentSummaryBySubject(
	ctx context.Context,
	purpose PaymentPurpose,
	subjectID SubjectID,
) (PaymentSummary, error) {
	if store == nil || store.db == nil {
		return PaymentSummary{}, ErrPaymentRepositoryFailure
	}
	if !purpose.valid() {
		return PaymentSummary{}, invalidField("payment_purpose", "is unsupported")
	}
	if err := validateSubjectID(subjectID); err != nil {
		return PaymentSummary{}, err
	}

	payment, err := scanPayment(store.db.QueryRow(ctx, `
		SELECT `+paymentProjection+`
		FROM billing.payments
		WHERE purpose=$1 AND subject_id=$2::uuid`, purpose, subjectID))
	if errors.Is(err, pgx.ErrNoRows) {
		return PaymentSummary{}, ErrPaymentNotFound
	}
	if err != nil {
		return PaymentSummary{}, mapBillingReadError("find payment summary", err)
	}
	remaining, err := payment.RemainingAmount()
	if err != nil {
		return PaymentSummary{}, fmt.Errorf("find payment summary: %w", err)
	}
	summary := PaymentSummary{Payment: payment, Remaining: remaining}

	plan, err := scanInstallmentPlan(store.db.QueryRow(ctx, `
		SELECT id::text,payment_id::text,cohort_starts_at,initial_amount_minor,
		       installment_count,interval_days,grace_days,status,
		       activation_event_id::text,activated_at,completed_at,created_at,updated_at
		FROM billing.installment_plans
		WHERE payment_id=$1::uuid`, payment.ID), payment.AmountDue.Currency)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return PaymentSummary{}, mapBillingReadError("find installment plan summary", err)
	}
	if err == nil {
		summary.Plan = &plan
		rows, queryErr := store.db.Query(ctx, `
			SELECT id::text,plan_id::text,sequence,amount_due_minor,cumulative_due_minor,
			       due_at,status,paid_at,overdue_at,created_at,updated_at
			FROM billing.installments
			WHERE plan_id=$1::uuid
			ORDER BY sequence`, plan.ID)
		if queryErr != nil {
			return PaymentSummary{}, mapBillingReadError("list installment summary", queryErr)
		}
		for rows.Next() {
			installment, scanErr := scanInstallment(rows, payment.AmountDue.Currency)
			if scanErr != nil {
				rows.Close()
				return PaymentSummary{}, mapBillingReadError("scan installment summary", scanErr)
			}
			summary.Installments = append(summary.Installments, installment)
		}
		if rowsErr := rows.Err(); rowsErr != nil {
			rows.Close()
			return PaymentSummary{}, mapBillingReadError("list installment summary", rowsErr)
		}
		rows.Close()
	}

	rows, err := store.db.Query(ctx, `
		SELECT id::text,number,payment_id::text,transaction_id::text,
		       amount_minor,currency,issued_at,created_at
		FROM billing.receipts
		WHERE payment_id=$1::uuid
		ORDER BY issued_at,id`, payment.ID)
	if err != nil {
		return PaymentSummary{}, mapBillingReadError("list receipt summary", err)
	}
	for rows.Next() {
		var receipt Receipt
		var amount int64
		var currency Currency
		if scanErr := rows.Scan(&receipt.ID, &receipt.Number, &receipt.PaymentID, &receipt.TransactionID, &amount, &currency, &receipt.IssuedAt, &receipt.CreatedAt); scanErr != nil {
			rows.Close()
			return PaymentSummary{}, mapBillingReadError("scan receipt summary", scanErr)
		}
		receipt.Amount = Money{MinorUnits: amount, Currency: currency}
		if validateErr := receipt.Validate(); validateErr != nil {
			rows.Close()
			return PaymentSummary{}, fmt.Errorf("scan receipt summary: %w", validateErr)
		}
		summary.Receipts = append(summary.Receipts, receipt)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return PaymentSummary{}, mapBillingReadError("list receipt summary", err)
	}
	rows.Close()
	return summary, nil
}

func scanInstallmentPlan(row rowScanner, currency Currency) (InstallmentPlan, error) {
	var plan InstallmentPlan
	var initial int64
	err := row.Scan(
		&plan.ID, &plan.PaymentID, &plan.CohortStartsAt, &initial,
		&plan.Count, &plan.IntervalDays, &plan.GraceDays, &plan.Status,
		&plan.ActivationEventID, &plan.ActivatedAt, &plan.CompletedAt,
		&plan.CreatedAt, &plan.UpdatedAt,
	)
	if err != nil {
		return InstallmentPlan{}, err
	}
	plan.InitialAmount = Money{MinorUnits: initial, Currency: currency}
	return plan, nil
}

func scanInstallment(row rowScanner, currency Currency) (Installment, error) {
	var installment Installment
	var amount int64
	err := row.Scan(
		&installment.ID, &installment.PlanID, &installment.Sequence, &amount,
		&installment.CumulativeDueMinor, &installment.DueAt, &installment.Status,
		&installment.PaidAt, &installment.OverdueAt,
		&installment.CreatedAt, &installment.UpdatedAt,
	)
	if err != nil {
		return Installment{}, err
	}
	installment.AmountDue = Money{MinorUnits: amount, Currency: currency}
	return installment, nil
}
