package billing_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

func TestManualPaymentAtomicReplayAndBoundsAgainstPostgreSQL(t *testing.T) {
	database := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	pool := database.OpenPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	now := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	paymentID, payerID, subjectID := "71000000-0000-4000-8000-000000000001", "72000000-0000-4000-8000-000000000002", "73000000-0000-4000-8000-000000000003"
	if _, err := pool.Exec(ctx, `INSERT INTO billing.payments(id,payer_user_id,purpose,subject_id,amount_due_minor,allocated_amount_minor,currency,status,status_changed_at,created_at,updated_at) VALUES($1::uuid,$2::uuid,'academy_enrollment',$3::uuid,25000000,0,'NGN','pending',$4,$4,$4)`, paymentID, payerID, subjectID, now); err != nil {
		t.Fatal(err)
	}
	checkoutTransactionID := "75000000-0000-4000-8000-000000000005"
	if _, err := pool.Exec(ctx, `INSERT INTO billing.transactions(id,payment_id,provider,provider_reference,amount_minor,fee_minor,currency,status,status_changed_at,created_at,updated_at) VALUES($1::uuid,$2::uuid,'paystack','KYN-PENDING-CHECKOUT',25000000,0,'NGN','pending',$3,$3,$3)`, checkoutTransactionID, paymentID, now); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO billing.checkout_sessions(transaction_id,payment_id,provider,authorization_url,access_code,status,created_at,updated_at) VALUES($1::uuid,$2::uuid,'paystack','https://checkout.paystack.com/manual-test','manual_test_access','active',$3,$3)`, checkoutTransactionID, paymentID, now); err != nil {
		t.Fatal(err)
	}
	service, err := billing.NewManualPaymentService(pool, manualAuthorizer{allowed: true})
	if err != nil {
		t.Fatal(err)
	}
	input := billing.RecordManualPaymentInput{ActorID: "74000000-0000-4000-8000-000000000004", SubjectID: billing.SubjectID(subjectID), Amount: billing.Money{MinorUnits: 10_000_000, Currency: billing.CurrencyNGN}, Source: "bank_transfer", ExternalReference: "BANK-TRANSFER-001", ReceivedAt: now.Add(10 * time.Minute)}
	first, err := service.Record(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	if first.Payment.Status != billing.PaymentStatusPartiallyPaid || first.Payment.AllocatedAmount.MinorUnits != 10_000_000 || first.Transaction.ID == "" || first.Receipt.ID == "" || first.Allocation.ID == "" {
		t.Fatalf("first result=%+v", first)
	}
	replay, err := service.Record(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	if !replay.Replayed || replay.Transaction.ID != first.Transaction.ID || replay.Receipt.ID != first.Receipt.ID {
		t.Fatalf("replay=%+v first=%+v", replay, first)
	}
	var transactions, allocations, receipts, manual, events, invalidatedCheckouts int
	if err := pool.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM billing.transactions WHERE payment_id=$1::uuid),(SELECT COUNT(*) FROM billing.allocations WHERE payment_id=$1::uuid),(SELECT COUNT(*) FROM billing.receipts WHERE payment_id=$1::uuid),(SELECT COUNT(*) FROM billing.manual_payment_records),(SELECT COUNT(*) FROM shared.outbox_events WHERE event_type='billing.payment.received.v1' AND subject=$2),(SELECT COUNT(*) FROM billing.checkout_sessions WHERE payment_id=$1::uuid AND status='invalidated' AND invalidated_at IS NOT NULL)`, paymentID, paymentID).Scan(&transactions, &allocations, &receipts, &manual, &events, &invalidatedCheckouts); err != nil {
		t.Fatal(err)
	}
	if transactions != 2 || allocations != 1 || receipts != 1 || manual != 1 || events != 1 || invalidatedCheckouts != 1 {
		t.Fatalf("row counts=%d/%d/%d/%d/%d invalidated=%d", transactions, allocations, receipts, manual, events, invalidatedCheckouts)
	}
	if _, err := pool.Exec(ctx, `UPDATE billing.manual_payment_records SET source='pos' WHERE transaction_id=$1::uuid`, first.Transaction.ID); err == nil {
		t.Fatal("manual payment audit record update unexpectedly succeeded")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM billing.manual_payment_records WHERE transaction_id=$1::uuid`, first.Transaction.ID); err == nil {
		t.Fatal("manual payment audit record delete unexpectedly succeeded")
	}
	tooMuch := input
	tooMuch.ExternalReference = "BANK-TRANSFER-002"
	tooMuch.Amount.MinorUnits = 16_000_000
	if _, err := service.Record(ctx, tooMuch); !errors.Is(err, billing.ErrManualPaymentConflict) {
		t.Fatalf("overpayment error=%v", err)
	}
	denied, _ := billing.NewManualPaymentService(pool, manualAuthorizer{})
	if _, err := denied.Record(ctx, input); !errors.Is(err, billing.ErrManualPaymentForbidden) {
		t.Fatalf("forbidden error=%v", err)
	}

	mismatchedReplay := input
	mismatchedReplay.Source = "cash"
	if _, err := service.Record(ctx, mismatchedReplay); !errors.Is(err, billing.ErrManualPaymentConflict) {
		t.Fatalf("mismatched replay source error=%v", err)
	}
	mismatchedReplay = input
	mismatchedReplay.ReceivedAt = input.ReceivedAt.Add(time.Second)
	if _, err := service.Record(ctx, mismatchedReplay); !errors.Is(err, billing.ErrManualPaymentConflict) {
		t.Fatalf("mismatched replay timestamp error=%v", err)
	}

	finalInput := input
	finalInput.ExternalReference = "BANK-TRANSFER-003"
	finalInput.Amount.MinorUnits = 15_000_000
	finalInput.ReceivedAt = now.Add(20 * time.Minute)
	completed, err := service.Record(ctx, finalInput)
	if err != nil || completed.Payment.Status != billing.PaymentStatusPaid || completed.Payment.AllocatedAmount.MinorUnits != 25_000_000 {
		t.Fatalf("completed settlement=%+v, error=%v", completed, err)
	}
	completedReplay, err := service.Record(ctx, finalInput)
	if err != nil || !completedReplay.Replayed || completedReplay.Transaction.ID != completed.Transaction.ID ||
		completedReplay.Receipt.ID != completed.Receipt.ID || completedReplay.Payment.Status != billing.PaymentStatusPaid {
		t.Fatalf("completed replay=%+v, error=%v", completedReplay, err)
	}
	if err := pool.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM billing.manual_payment_records),(SELECT COUNT(*) FROM shared.outbox_events WHERE event_type='billing.payment.received.v1' AND subject=$1)`, paymentID).Scan(&manual, &events); err != nil {
		t.Fatal(err)
	}
	if manual != 2 || events != 2 {
		t.Fatalf("completed replay rows manual=%d events=%d", manual, events)
	}
}

type manualAuthorizer struct{ allowed bool }

func (authorizer manualAuthorizer) HasPermission(context.Context, billing.UserID, string) (bool, error) {
	return authorizer.allowed, nil
}
