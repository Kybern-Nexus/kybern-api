package billing

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const PermissionRecordManualPayment = "billing.payment.record"

var (
	ErrManualPaymentForbidden   = errors.New("manual payment recording is forbidden")
	ErrManualPaymentConflict    = errors.New("manual payment conflicts with Billing state")
	ErrManualPaymentUnavailable = errors.New("manual payment recording is unavailable")
)

type ManualPaymentAuthorizer interface {
	HasPermission(context.Context, UserID, string) (bool, error)
}

type RecordManualPaymentInput struct {
	ActorID           UserID
	SubjectID         SubjectID
	Amount            Money
	Source            string
	ExternalReference string
	ReceivedAt        time.Time
}

type ManualPaymentResult struct {
	Payment     Payment
	Transaction Transaction
	Receipt     Receipt
	Allocation  Allocation
	Replayed    bool
}

type ManualPaymentService struct {
	db         PaymentInitializationDatabase
	authorizer ManualPaymentAuthorizer
	clock      BillingClock
}

func NewManualPaymentService(db PaymentInitializationDatabase, authorizer ManualPaymentAuthorizer) (*ManualPaymentService, error) {
	if db == nil || authorizer == nil {
		return nil, ErrManualPaymentUnavailable
	}
	return &ManualPaymentService{db: db, authorizer: authorizer, clock: utcBillingClock{}}, nil
}

func (service *ManualPaymentService) Record(ctx context.Context, input RecordManualPaymentInput) (ManualPaymentResult, error) {
	if service == nil || service.db == nil || service.authorizer == nil {
		return ManualPaymentResult{}, ErrManualPaymentUnavailable
	}
	if err := validateUserID(input.ActorID); err != nil {
		return ManualPaymentResult{}, err
	}
	allowed, err := service.authorizer.HasPermission(ctx, input.ActorID, PermissionRecordManualPayment)
	if err != nil {
		return ManualPaymentResult{}, fmt.Errorf("%w: authorize recorder", ErrManualPaymentUnavailable)
	}
	if !allowed {
		return ManualPaymentResult{}, ErrManualPaymentForbidden
	}
	if err := validateSubjectID(input.SubjectID); err != nil {
		return ManualPaymentResult{}, err
	}
	if err := validatePositiveMoney("manual_payment_amount", input.Amount); err != nil {
		return ManualPaymentResult{}, err
	}
	if input.Source != "bank_transfer" && input.Source != "cash" && input.Source != "pos" && input.Source != "other" {
		return ManualPaymentResult{}, invalidField("manual_payment_source", "is unsupported")
	}
	if err := validateExternalReference("external_reference", input.ExternalReference); err != nil {
		return ManualPaymentResult{}, err
	}
	now := service.clock.Now().UTC()
	received := input.ReceivedAt.UTC().Truncate(time.Microsecond)
	if received.IsZero() {
		return ManualPaymentResult{}, invalidField("received_at", "must be within the permitted reconciliation window")
	}
	return service.persist(ctx, input, received, now)
}

func (service *ManualPaymentService) persist(ctx context.Context, input RecordManualPaymentInput, received, recorded time.Time) (ManualPaymentResult, error) {
	var result ManualPaymentResult
	err := service.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		payment, err := scanPayment(tx.QueryRow(ctx, `SELECT `+paymentProjection+` FROM billing.payments WHERE purpose=$1 AND subject_id=$2::uuid FOR UPDATE`, PaymentPurposeAcademyEnrollment, input.SubjectID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrPaymentNotFound
		}
		if err != nil {
			return err
		}
		if payment.PayerUserID == input.ActorID {
			return ErrManualPaymentForbidden
		}
		var existingID, existingSubject, existingSource string
		var existingAmount int64
		var existingReceived time.Time
		err = tx.QueryRow(ctx, `
			SELECT transaction.id::text,transaction.amount_minor,payment.subject_id::text,
			       manual.source,manual.received_at
			FROM billing.transactions transaction
			JOIN billing.payments payment ON payment.id=transaction.payment_id
			JOIN billing.manual_payment_records manual ON manual.transaction_id=transaction.id
			WHERE transaction.provider='manual' AND transaction.provider_reference=$1
			  AND transaction.status='succeeded'`, input.ExternalReference).
			Scan(&existingID, &existingAmount, &existingSubject, &existingSource, &existingReceived)
		if err == nil {
			if existingAmount != input.Amount.MinorUnits || existingSubject != string(input.SubjectID) ||
				existingSource != input.Source || !existingReceived.Equal(received) {
				return ErrManualPaymentConflict
			}
			var receiptID, allocationID string
			if scanErr := tx.QueryRow(ctx, `SELECT receipt.id::text,allocation.id::text FROM billing.receipts receipt JOIN billing.allocations allocation ON allocation.transaction_id=receipt.transaction_id WHERE receipt.transaction_id=$1::uuid`, existingID).Scan(&receiptID, &allocationID); scanErr != nil {
				return scanErr
			}
			result = ManualPaymentResult{Payment: payment, Transaction: Transaction{ID: TransactionID(existingID)}, Receipt: Receipt{ID: ReceiptID(receiptID)}, Allocation: Allocation{ID: AllocationID(allocationID)}, Replayed: true}
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		// The reconciliation window restricts new evidence only. An exact
		// durable idempotency replay remains valid after the window has elapsed.
		if received.After(recorded.Add(time.Minute)) || received.Before(recorded.AddDate(0, -6, 0)) {
			return invalidField("received_at", "must be within the permitted reconciliation window")
		}
		if payment.Status != PaymentStatusPending && payment.Status != PaymentStatusPartiallyPaid {
			return ErrManualPaymentConflict
		}
		remaining, err := payment.RemainingAmount()
		if err != nil {
			return err
		}
		if input.Amount.Currency != remaining.Currency || input.Amount.MinorUnits > remaining.MinorUnits {
			return ErrManualPaymentConflict
		}
		transaction, err := NewTransaction(TransactionID(uuid.NewString()), payment, PaymentProviderManual, input.ExternalReference, input.Amount, recorded)
		if err != nil {
			return err
		}
		if err := transaction.Succeed(input.ExternalReference, input.Source, input.Amount, Money{Currency: input.Amount.Currency}, recorded); err != nil {
			return err
		}
		allocation, err := payment.AllocateTransaction(AllocationID(uuid.NewString()), transaction, input.Amount, recorded)
		if err != nil {
			return err
		}
		receiptID := ReceiptID(uuid.NewString())
		receipt, err := NewReceipt(receiptID, webhookReceiptNumber(receiptID, recorded), transaction, recorded)
		if err != nil {
			return err
		}
		if _, err = insertTransaction(ctx, tx, transaction); err != nil {
			return err
		}
		if err = insertAllocation(ctx, tx, allocation); err != nil {
			return err
		}
		if err = persistAllocatedPayment(ctx, tx, payment); err != nil {
			return err
		}
		// An off-platform settlement changes the server-side remainder. Any
		// previously issued checkout still carries the older collection amount,
		// so it must no longer be resumable or presented to the payer.
		if _, err = tx.Exec(ctx, `UPDATE billing.checkout_sessions SET status='invalidated',invalidated_at=$2,updated_at=$2 WHERE payment_id=$1::uuid AND status='active'`, payment.ID, recorded); err != nil {
			return err
		}
		if err = insertReceipt(ctx, tx, receipt); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO billing.manual_payment_records(transaction_id,recorded_by_user_id,source,external_reference,received_at,recorded_at) VALUES($1::uuid,$2::uuid,$3,$4,$5,$6)`, transaction.ID, input.ActorID, input.Source, input.ExternalReference, received, recorded); err != nil {
			return err
		}
		event, err := NewPaymentReceivedEvent(payment, transaction, receipt, allocation)
		if err != nil {
			return err
		}
		if _, err = outbox.NewRepository(tx).Enqueue(ctx, event); err != nil {
			return err
		}
		result = ManualPaymentResult{Payment: payment, Transaction: transaction, Receipt: receipt, Allocation: allocation}
		return nil
	})
	if err != nil {
		if errors.Is(err, ErrPaymentNotFound) || errors.Is(err, ErrManualPaymentConflict) || errors.Is(err, ErrManualPaymentForbidden) || errors.Is(err, ErrInvalidModel) {
			return ManualPaymentResult{}, err
		}
		return ManualPaymentResult{}, fmt.Errorf("%w: persist settlement", ErrManualPaymentUnavailable)
	}
	return result, nil
}
