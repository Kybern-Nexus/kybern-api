package httpapi

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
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

	paidAt := time.Now().UTC().Add(time.Second).Truncate(time.Millisecond)
	validBody := webhookBody(initialized.Transaction.ProviderReference, 25_000_000, paidAt)
	invalidSignature := performWebhook(server, validBody, "00")
	if invalidSignature.Code != http.StatusUnauthorized {
		t.Fatalf("invalid signature status/body = %d/%s", invalidSignature.Code, invalidSignature.Body)
	}
	mismatch := webhookBody(initialized.Transaction.ProviderReference, 24_000_000, paidAt)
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
}

type webhookProviderStub struct{}

func (webhookProviderStub) Initialize(_ context.Context, request billing.ProviderInitializationRequest) (billing.ProviderInitialization, error) {
	return billing.ProviderInitialization{
		AuthorizationURL: "https://checkout.paystack.com/webhook_test",
		AccessCode:       "webhook_test", Reference: request.Reference,
	}, nil
}

func webhookBody(reference string, amount int64, paidAt time.Time) []byte {
	return []byte(fmt.Sprintf(`{"event":"charge.success","data":{"id":5099260517,"status":"success","reference":%q,"amount":%d,"currency":"NGN","paid_at":%q,"channel":"card","fees":375000,"customer":{"email":"must-not-be-stored@example.com"}}}`, reference, amount, paidAt.Format(time.RFC3339Nano)))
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
