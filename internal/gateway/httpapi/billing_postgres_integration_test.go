package httpapi

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/billing/paystack"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

const webhookIntegrationSecret = "sk_test_webhook-integration"

func TestPaystackWebhookEndToEndAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	pool := testDatabase.OpenPool(t)
	initializer, err := billing.NewPostgreSQLPaymentInitializationService(pool, webhookProviderStub{})
	if err != nil {
		t.Fatalf("create initializer: %v", err)
	}
	amount, err := billing.NewMoney(25_000_000, billing.CurrencyNGN)
	if err != nil {
		t.Fatalf("create amount: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	initialized, err := initializer.Initialize(ctx, billing.InitializePaymentInput{
		PayerUserID:   "71000000-0000-4000-8000-000000000001",
		SubjectID:     "72000000-0000-4000-8000-000000000002",
		CustomerEmail: "applicant@example.com", AmountDue: amount,
	})
	if err != nil {
		t.Fatalf("initialize payment: %v", err)
	}
	verifier, err := paystack.NewWebhookVerifier(webhookIntegrationSecret)
	if err != nil {
		t.Fatalf("create verifier: %v", err)
	}
	processor, err := billing.NewPostgreSQLPaystackWebhookService(pool)
	if err != nil {
		t.Fatalf("create processor: %v", err)
	}
	api, err := NewBillingAPI(slog.Default(), verifier, processor, nil)
	if err != nil {
		t.Fatalf("create Billing API: %v", err)
	}
	server := NewServer(8080, slog.Default(), WithBillingAPI(api))

	paidAt := time.Now().UTC().Add(time.Second).Truncate(time.Microsecond).
		Add(789 * time.Nanosecond)
	persistedPaidAt := paidAt.Truncate(time.Microsecond)
	validBody := webhookBody(initialized.Transaction.ProviderReference, 25_000_000, paidAt, "5099260517")
	invalidSignature := performWebhook(server, validBody, "00")
	if invalidSignature.Code != http.StatusUnauthorized {
		t.Fatalf("invalid signature status/body = %d/%s", invalidSignature.Code, invalidSignature.Body)
	}
	mismatch := webhookBody(initialized.Transaction.ProviderReference, 24_000_000, paidAt, "5099260517")
	mismatched := performWebhook(server, mismatch, webhookSignature(mismatch))
	if mismatched.Code != http.StatusUnprocessableEntity {
		t.Fatalf("mismatched amount status/body = %d/%s", mismatched.Code, mismatched.Body)
	}

	unsupported := []byte(`{"event":"customeridentification.success","data":{"email":"private@example.com"}}`)
	ignored := performWebhook(server, unsupported, webhookSignature(unsupported))
	if ignored.Code != http.StatusOK {
		t.Fatalf("unsupported event status/body = %d/%s", ignored.Code, ignored.Body)
	}

	const workers = 4
	start := make(chan struct{})
	statuses := make(chan int, workers)
	var group sync.WaitGroup
	for range workers {
		group.Add(1)
		go func() {
			defer group.Done()
			<-start
			statuses <- performWebhook(server, validBody, webhookSignature(validBody)).Code
		}()
	}
	close(start)
	group.Wait()
	close(statuses)
	for status := range statuses {
		if status != http.StatusOK {
			t.Errorf("concurrent webhook status = %d", status)
		}
	}

	var paymentStatus, transactionStatus, checkoutStatus string
	var allocations, receipts, webhookReceipts int
	if err := pool.QueryRow(ctx, `
		SELECT payment.status, transaction.status, checkout.status,
		       (SELECT COUNT(*) FROM billing.allocations WHERE transaction_id = transaction.id),
		       (SELECT COUNT(*) FROM billing.receipts WHERE transaction_id = transaction.id),
		       (SELECT COUNT(*) FROM billing.webhook_receipts WHERE transaction_id = transaction.id)
		FROM billing.transactions AS transaction
		JOIN billing.payments AS payment ON payment.id = transaction.payment_id
		JOIN billing.checkout_sessions AS checkout ON checkout.transaction_id = transaction.id
		WHERE transaction.id = $1::uuid`, initialized.Transaction.ID,
	).Scan(&paymentStatus, &transactionStatus, &checkoutStatus, &allocations, &receipts, &webhookReceipts); err != nil {
		t.Fatalf("read settled lifecycle: %v", err)
	}
	if paymentStatus != "paid" || transactionStatus != "succeeded" || checkoutStatus != "consumed" ||
		allocations != 1 || receipts != 1 || webhookReceipts != 1 {
		t.Fatalf("settled status/counts = %s/%s/%s %d/%d/%d", paymentStatus, transactionStatus, checkoutStatus, allocations, receipts, webhookReceipts)
	}

	var rawPayloadColumns int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM information_schema.columns
		WHERE table_schema = 'billing' AND table_name = 'webhook_receipts'
		  AND column_name IN ('payload', 'raw_payload', 'signature', 'email')`,
	).Scan(&rawPayloadColumns); err != nil {
		t.Fatalf("inspect webhook columns: %v", err)
	}
	if rawPayloadColumns != 0 {
		t.Fatalf("raw webhook/PII columns = %d, want 0", rawPayloadColumns)
	}

	var eventType, eventSource, eventSubject, eventPayload string
	var eventVersion, paymentEventCount int
	if err := pool.QueryRow(ctx, `
		SELECT event_type, event_version, source, subject, payload::text,
		       COUNT(*) OVER ()
		FROM shared.outbox_events
		WHERE subject = $1`, initialized.Payment.ID,
	).Scan(&eventType, &eventVersion, &eventSource, &eventSubject, &eventPayload, &paymentEventCount); err != nil {
		t.Fatalf("read payment event: %v", err)
	}
	if paymentEventCount != 1 || eventType != billing.PaymentReceivedEventType || eventVersion != 1 ||
		eventSource != "kybern-api/billing" || eventSubject != string(initialized.Payment.ID) {
		t.Fatalf("payment event envelope/count = %s/%d/%s/%s count=%d", eventType, eventVersion, eventSource, eventSubject, paymentEventCount)
	}
	var payload billing.PaymentReceivedEventPayload
	if err := json.Unmarshal([]byte(eventPayload), &payload); err != nil {
		t.Fatalf("decode payment event: %v", err)
	}
	if payload.PaymentID != initialized.Payment.ID || payload.TransactionID != initialized.Transaction.ID ||
		payload.PayerUserID != initialized.Payment.PayerUserID || payload.SubjectID != initialized.Payment.SubjectID ||
		payload.AmountReceivedMinor != 25_000_000 || payload.AmountDueMinor != 25_000_000 ||
		payload.AllocatedMinor != 25_000_000 || payload.Currency != billing.CurrencyNGN ||
		payload.PaymentStatus != billing.PaymentStatusPaid ||
		!payload.ReceivedAt.Equal(persistedPaidAt) {
		t.Fatalf("payment event payload = %+v", payload)
	}
	for _, forbidden := range []string{"must-not-be-stored@example.com", "5099260517", webhookSignature(validBody), "authorization", "accessCode"} {
		if strings.Contains(eventPayload, forbidden) {
			t.Errorf("payment event contains forbidden provider/private value %q: %s", forbidden, eventPayload)
		}
	}

	assertPaymentEventRollbackAndRecovery(t, ctx, pool, initializer, server, amount)
}

func assertPaymentEventRollbackAndRecovery(
	t *testing.T,
	ctx context.Context,
	pool billing.PaymentInitializationDatabase,
	initializer *billing.PaymentInitializationService,
	server *Server,
	amount billing.Money,
) {
	t.Helper()
	initialized, err := initializer.Initialize(ctx, billing.InitializePaymentInput{
		PayerUserID:   "73000000-0000-4000-8000-000000000003",
		SubjectID:     "74000000-0000-4000-8000-000000000004",
		CustomerEmail: "rollback@example.com", AmountDue: amount,
	})
	if err != nil {
		t.Fatalf("initialize rollback payment: %v", err)
	}
	dropFailureTrigger := func() {
		_, _ = pool.Exec(ctx, `DROP TRIGGER IF EXISTS reject_payment_received_event ON shared.outbox_events`)
		_, _ = pool.Exec(ctx, `DROP FUNCTION IF EXISTS shared.reject_payment_received_event()`)
	}
	t.Cleanup(dropFailureTrigger)
	if _, err := pool.Exec(ctx, `
		CREATE FUNCTION shared.reject_payment_received_event() RETURNS trigger
		LANGUAGE plpgsql AS $function$
		BEGIN
		    IF NEW.event_type = 'billing.payment.received.v1' THEN
		        RAISE EXCEPTION USING ERRCODE = '23514',
		            CONSTRAINT = 'reject_payment_received_event';
		    END IF;
		    RETURN NEW;
		END
		$function$;
		CREATE TRIGGER reject_payment_received_event
		BEFORE INSERT ON shared.outbox_events
		FOR EACH ROW EXECUTE FUNCTION shared.reject_payment_received_event()`); err != nil {
		t.Fatalf("install outbox failure trigger: %v", err)
	}

	paidAt := time.Now().UTC().Add(time.Second).Truncate(time.Millisecond)
	body := webhookBody(initialized.Transaction.ProviderReference, amount.MinorUnits, paidAt, "5099260518")
	failed := performWebhook(server, body, webhookSignature(body))
	if failed.Code != http.StatusServiceUnavailable {
		t.Fatalf("outbox failure status/body = %d/%s", failed.Code, failed.Body)
	}
	assertPaymentPersistenceCounts(t, ctx, pool, initialized.Transaction.ID, "pending", "pending", "active", 0, 0, 0, 0)

	dropFailureTrigger()
	recovered := performWebhook(server, body, webhookSignature(body))
	if recovered.Code != http.StatusOK {
		t.Fatalf("recovered webhook status/body = %d/%s", recovered.Code, recovered.Body)
	}
	assertPaymentPersistenceCounts(t, ctx, pool, initialized.Transaction.ID, "paid", "succeeded", "consumed", 1, 1, 1, 1)
}

func assertPaymentPersistenceCounts(
	t *testing.T,
	ctx context.Context,
	db billing.PaymentInitializationDatabase,
	transactionID billing.TransactionID,
	wantPayment, wantTransaction, wantCheckout string,
	wantAllocations, wantReceipts, wantWebhookReceipts, wantEvents int,
) {
	t.Helper()
	var paymentStatus, transactionStatus, checkoutStatus string
	var allocations, receipts, webhookReceipts, events int
	if err := db.QueryRow(ctx, `
		SELECT payment.status, transaction.status, checkout.status,
		       (SELECT COUNT(*) FROM billing.allocations WHERE transaction_id = transaction.id),
		       (SELECT COUNT(*) FROM billing.receipts WHERE transaction_id = transaction.id),
		       (SELECT COUNT(*) FROM billing.webhook_receipts WHERE transaction_id = transaction.id),
		       (SELECT COUNT(*) FROM shared.outbox_events WHERE subject = payment.id::text)
		FROM billing.transactions AS transaction
		JOIN billing.payments AS payment ON payment.id = transaction.payment_id
		JOIN billing.checkout_sessions AS checkout ON checkout.transaction_id = transaction.id
		WHERE transaction.id = $1::uuid`, transactionID,
	).Scan(&paymentStatus, &transactionStatus, &checkoutStatus, &allocations, &receipts, &webhookReceipts, &events); err != nil {
		t.Fatalf("read payment persistence counts: %v", err)
	}
	if paymentStatus != wantPayment || transactionStatus != wantTransaction || checkoutStatus != wantCheckout ||
		allocations != wantAllocations || receipts != wantReceipts || webhookReceipts != wantWebhookReceipts || events != wantEvents {
		t.Fatalf("payment persistence status/counts = %s/%s/%s %d/%d/%d/%d, want %s/%s/%s %d/%d/%d/%d",
			paymentStatus, transactionStatus, checkoutStatus, allocations, receipts, webhookReceipts, events,
			wantPayment, wantTransaction, wantCheckout, wantAllocations, wantReceipts, wantWebhookReceipts, wantEvents)
	}
}

type webhookProviderStub struct{}

func (webhookProviderStub) Initialize(_ context.Context, request billing.ProviderInitializationRequest) (billing.ProviderInitialization, error) {
	return billing.ProviderInitialization{
		AuthorizationURL: "https://checkout.paystack.com/webhook_test",
		AccessCode:       "webhook_" + request.Reference, Reference: request.Reference,
	}, nil
}

func webhookBody(reference string, amount int64, paidAt time.Time, providerTransactionID string) []byte {
	return []byte(fmt.Sprintf(`{"event":"charge.success","data":{"id":%s,"status":"success","reference":%q,"amount":%d,"currency":"NGN","paid_at":%q,"channel":"card","fees":375000,"customer":{"email":"must-not-be-stored@example.com"}}}`, providerTransactionID, reference, amount, paidAt.Format(time.RFC3339Nano)))
}

func webhookSignature(body []byte) string {
	mac := hmac.New(sha512.New, []byte(webhookIntegrationSecret))
	_, _ = mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}

func performWebhook(server *Server, body []byte, signature string) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, paystackWebhookPath, bytes.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Paystack-Signature", signature)
	server.httpServer.Handler.ServeHTTP(recorder, request)
	return recorder
}
