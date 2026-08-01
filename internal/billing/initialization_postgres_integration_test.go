package billing_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/billing/paystack"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

func TestPaymentInitializationLifecycleAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	pool := testDatabase.OpenPool(t)

	var providerCalls atomic.Int32
	provider := newPaystackTestClient(t, &providerCalls)
	service, err := billing.NewPostgreSQLPaymentInitializationService(pool, provider)
	if err != nil {
		t.Fatalf("NewPostgreSQLPaymentInitializationService() error = %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	input := paymentInitializationInput(t,
		"61000000-0000-4000-8000-000000000001",
		"62000000-0000-4000-8000-000000000002",
		"applicant@example.com",
	)
	first, err := service.Initialize(ctx, input)
	if err != nil {
		t.Fatalf("first Initialize() error = %v", err)
	}
	resumed, err := service.Initialize(ctx, input)
	if err != nil {
		t.Fatalf("resumed Initialize() error = %v", err)
	}
	if first.Payment.ID != resumed.Payment.ID || first.Transaction.ID != resumed.Transaction.ID ||
		first.Checkout.AccessCode != resumed.Checkout.AccessCode || providerCalls.Load() != 1 {
		t.Fatalf("resumed initialization = %+v, first = %+v, provider calls = %d", resumed, first, providerCalls.Load())
	}
	assertInitializationRows(t, ctx, pool, input.SubjectID, 1, 1, 1)

	concurrentInput := paymentInitializationInput(t,
		"63000000-0000-4000-8000-000000000003",
		"64000000-0000-4000-8000-000000000004",
		"concurrent@example.com",
	)
	start := make(chan struct{})
	results := make(chan billing.PaymentInitialization, 2)
	errors := make(chan error, 2)
	var workers sync.WaitGroup
	for range 2 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			<-start
			result, initializeErr := service.Initialize(ctx, concurrentInput)
			results <- result
			errors <- initializeErr
		}()
	}
	close(start)
	workers.Wait()
	close(results)
	close(errors)
	for initializeErr := range errors {
		if initializeErr != nil {
			t.Fatalf("concurrent Initialize() error = %v", initializeErr)
		}
	}
	var concurrentResults []billing.PaymentInitialization
	for result := range results {
		concurrentResults = append(concurrentResults, result)
	}
	if len(concurrentResults) != 2 ||
		concurrentResults[0].Payment.ID != concurrentResults[1].Payment.ID ||
		concurrentResults[0].Transaction.ID != concurrentResults[1].Transaction.ID ||
		concurrentResults[0].Checkout.AccessCode != concurrentResults[1].Checkout.AccessCode {
		t.Fatalf("concurrent results = %+v", concurrentResults)
	}
	assertInitializationRows(t, ctx, pool, concurrentInput.SubjectID, 1, 1, 1)

	var sensitiveColumns int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM information_schema.columns
		WHERE table_schema = 'billing'
		  AND table_name = 'checkout_sessions'
		  AND column_name IN ('email', 'customer_email', 'secret', 'secret_key')`,
	).Scan(&sensitiveColumns); err != nil {
		t.Fatalf("inspect checkout session columns: %v", err)
	}
	if sensitiveColumns != 0 {
		t.Fatalf("checkout session sensitive column count = %d, want 0", sensitiveColumns)
	}
}

func newPaystackTestClient(t *testing.T, calls *atomic.Int32) *paystack.Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Bearer sk_test_integration-only" {
			t.Errorf("Paystack Authorization header = %q", request.Header.Get("Authorization"))
		}
		var payload struct {
			Email     string `json:"email"`
			Amount    string `json:"amount"`
			Reference string `json:"reference"`
			Metadata  string `json:"metadata"`
		}
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Errorf("decode Paystack initialization: %v", err)
			writer.WriteHeader(http.StatusBadRequest)
			return
		}
		call := calls.Add(1)
		writer.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(writer, `{
			"status":true,
			"data":{
				"authorization_url":"https://checkout.paystack.com/access_%d",
				"access_code":"access_%d",
				"reference":%q
			}
		}`, call, call, payload.Reference)
	}))
	t.Cleanup(server.Close)
	client, err := paystack.NewClient("sk_test_integration-only", paystack.Config{
		BaseURL: server.URL, Timeout: 2 * time.Second,
	}, server.Client())
	if err != nil {
		t.Fatalf("paystack.NewClient() error = %v", err)
	}
	return client
}

func paymentInitializationInput(
	t *testing.T,
	payer string,
	subject string,
	email string,
) billing.InitializePaymentInput {
	t.Helper()
	amount, err := billing.NewMoney(25_000_000, billing.CurrencyNGN)
	if err != nil {
		t.Fatalf("billing.NewMoney() error = %v", err)
	}
	return billing.InitializePaymentInput{
		PayerUserID: billing.UserID(payer), SubjectID: billing.SubjectID(subject),
		CustomerEmail: email, AmountDue: amount,
	}
}

func assertInitializationRows(
	t *testing.T,
	ctx context.Context,
	database *database.Pool,
	subjectID billing.SubjectID,
	wantPayments int,
	wantTransactions int,
	wantCheckouts int,
) {
	t.Helper()
	var payments, transactions, checkouts int
	if err := database.QueryRow(ctx, `
		SELECT
		    COUNT(DISTINCT payment.id),
		    COUNT(DISTINCT transaction.id),
		    COUNT(DISTINCT checkout.transaction_id)
		FROM billing.payments AS payment
		LEFT JOIN billing.transactions AS transaction ON transaction.payment_id = payment.id
		LEFT JOIN billing.checkout_sessions AS checkout ON checkout.transaction_id = transaction.id
		WHERE payment.purpose = 'academy_enrollment'
		  AND payment.subject_id = $1::uuid`, subjectID,
	).Scan(&payments, &transactions, &checkouts); err != nil {
		t.Fatalf("count payment initialization rows: %v", err)
	}
	if payments != wantPayments || transactions != wantTransactions || checkouts != wantCheckouts {
		t.Fatalf(
			"initialization payment/transaction/checkout rows = %d/%d/%d, want %d/%d/%d",
			payments, transactions, checkouts, wantPayments, wantTransactions, wantCheckouts,
		)
	}
}
