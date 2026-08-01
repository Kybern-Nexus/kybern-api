package billing

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestPaymentReceivedEventContainsStableFinancialFactsOnly(t *testing.T) {
	initialization := newTestPaymentInitialization(t)
	transaction := initialization.Transaction
	settledAt := initializationTestTime().Add(5*time.Minute + 123*time.Nanosecond)
	wantEventTime := settledAt.Truncate(time.Microsecond)
	if err := transaction.Succeed(
		"5099260517", "card", transaction.Amount,
		Money{MinorUnits: 375000, Currency: CurrencyNGN}, settledAt,
	); err != nil {
		t.Fatalf("Succeed() error = %v", err)
	}
	payment := initialization.Payment
	allocation, err := payment.AllocateTransaction(
		"45000000-0000-4000-8000-000000000005", transaction, transaction.Amount, settledAt,
	)
	if err != nil {
		t.Fatalf("AllocateTransaction() error = %v", err)
	}
	receipt, err := NewReceipt(
		"46000000-0000-4000-8000-000000000006", "KYN-2026-EVENT001", transaction, settledAt,
	)
	if err != nil {
		t.Fatalf("NewReceipt() error = %v", err)
	}
	event, err := NewPaymentReceivedEvent(payment, transaction, receipt, allocation)
	if err != nil {
		t.Fatalf("NewPaymentReceivedEvent() error = %v", err)
	}
	if event.Type != PaymentReceivedEventType || event.Version != 1 ||
		event.Source != "kybern-api/billing" || event.Subject != string(payment.ID) ||
		!event.OccurredAt.Equal(wantEventTime) {
		t.Fatalf("event envelope = %+v", event)
	}
	var payload PaymentReceivedEventPayload
	if err := json.Unmarshal(event.Payload, &payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	if payload.SubjectID != payment.SubjectID || payload.PayerUserID != payment.PayerUserID ||
		payload.AmountReceivedMinor != transaction.Amount.MinorUnits || payload.PaymentStatus != PaymentStatusPaid ||
		!payload.ReceivedAt.Equal(wantEventTime) {
		t.Fatalf("payload = %+v", payload)
	}
	for _, forbidden := range []string{"email", "providerTransaction", "accessCode", "authorization", "signature"} {
		if strings.Contains(strings.ToLower(string(event.Payload)), strings.ToLower(forbidden)) {
			t.Errorf("payload contains forbidden field %q: %s", forbidden, event.Payload)
		}
	}
}
