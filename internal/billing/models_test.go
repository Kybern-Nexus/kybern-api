package billing

import (
	"errors"
	"testing"
	"time"
)

const (
	testPaymentID     PaymentID     = "11000000-0000-4000-8000-000000000001"
	testTransactionID TransactionID = "12000000-0000-4000-8000-000000000002"
	testTransactionB  TransactionID = "12000000-0000-4000-8000-000000000003"
	testReceiptID     ReceiptID     = "13000000-0000-4000-8000-000000000003"
	testAllocationID  AllocationID  = "14000000-0000-4000-8000-000000000004"
	testAllocationB   AllocationID  = "14000000-0000-4000-8000-000000000005"
	testPayerID       UserID        = "15000000-0000-4000-8000-000000000005"
	testSubjectID     SubjectID     = "16000000-0000-4000-8000-000000000006"
)

func TestPaymentTransactionReceiptAndAllocationLifecycle(t *testing.T) {
	base := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	due := mustMoney(t, 25_000_000)
	payment, err := NewPayment(
		testPaymentID, testPayerID, PaymentPurposeAcademyEnrollment, testSubjectID, due, base,
	)
	if err != nil {
		t.Fatalf("NewPayment() error = %v", err)
	}
	if payment.Status != PaymentStatusPending || !payment.AllocatedAmount.IsZero() {
		t.Fatalf("new payment = %+v", payment)
	}

	deposit := mustMoney(t, 10_000_000)
	transaction, err := NewTransaction(
		testTransactionID, payment, PaymentProviderPaystack, "KYN-ACADEMY-0001", deposit, base.Add(time.Minute),
	)
	if err != nil {
		t.Fatalf("NewTransaction() error = %v", err)
	}
	settledAt := base.Add(2 * time.Minute)
	if err := transaction.Succeed("4099260516", "card", deposit, mustMoney(t, 150_000), settledAt); err != nil {
		t.Fatalf("Succeed() error = %v", err)
	}
	net, err := transaction.NetAmount()
	if err != nil || net.MinorUnits != 9_850_000 || net.Currency != CurrencyNGN {
		t.Fatalf("NetAmount() = %+v, %v", net, err)
	}

	receipt, err := NewReceipt(testReceiptID, "KYN-2026-000001", transaction, settledAt.Add(time.Second))
	if err != nil {
		t.Fatalf("NewReceipt() error = %v", err)
	}
	if receipt.PaymentID != payment.ID || receipt.TransactionID != transaction.ID || !receipt.Amount.Equal(deposit) {
		t.Fatalf("receipt = %+v", receipt)
	}

	allocation, err := payment.AllocateTransaction(
		testAllocationID, transaction, deposit, settledAt.Add(2*time.Second),
	)
	if err != nil {
		t.Fatalf("AllocateTransaction() error = %v", err)
	}
	if allocation.PaymentID != payment.ID || allocation.TransactionID != transaction.ID ||
		payment.Status != PaymentStatusPartiallyPaid || payment.AllocatedAmount.MinorUnits != deposit.MinorUnits {
		t.Fatalf("partial allocation/payment = %+v / %+v", allocation, payment)
	}
	remaining, err := payment.RemainingAmount()
	if err != nil || remaining.MinorUnits != 15_000_000 {
		t.Fatalf("RemainingAmount() = %+v, %v", remaining, err)
	}

	secondAt := payment.UpdatedAt.Add(time.Minute)
	second, err := NewTransaction(
		testTransactionB, payment, PaymentProviderPaystack, "KYN-ACADEMY-0002", remaining, secondAt,
	)
	if err != nil {
		t.Fatalf("NewTransaction(second) error = %v", err)
	}
	secondSettledAt := secondAt.Add(time.Minute)
	if err := second.Succeed("4099260517", "bank_transfer", remaining, mustMoney(t, 200_000), secondSettledAt); err != nil {
		t.Fatalf("Succeed(second) error = %v", err)
	}
	paidAt := secondSettledAt.Add(time.Second)
	if _, err := payment.AllocateTransaction(testAllocationB, second, remaining, paidAt); err != nil {
		t.Fatalf("AllocateTransaction(second) error = %v", err)
	}
	if payment.Status != PaymentStatusPaid || payment.PaidAt == nil || !payment.PaidAt.Equal(paidAt) ||
		!payment.AllocatedAmount.Equal(payment.AmountDue) {
		t.Fatalf("paid payment = %+v", payment)
	}
	remaining, err = payment.RemainingAmount()
	if err != nil || !remaining.IsZero() {
		t.Fatalf("paid RemainingAmount() = %+v, %v", remaining, err)
	}
}

func TestPaymentCancellationIsTerminalAndRequiresNoAllocation(t *testing.T) {
	payment := newTestPayment(t)
	cancelledAt := payment.UpdatedAt.Add(time.Minute)
	if err := payment.Cancel("Applicant withdrew before checkout.", cancelledAt); err != nil {
		t.Fatalf("Cancel() error = %v", err)
	}
	if payment.Status != PaymentStatusCancelled || payment.CancelledAt == nil ||
		payment.CancellationReason != "Applicant withdrew before checkout." {
		t.Fatalf("cancelled payment = %+v", payment)
	}
	if err := payment.Cancel("again", cancelledAt.Add(time.Minute)); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("second Cancel() error = %v", err)
	}
	if _, err := NewTransaction(
		testTransactionID, payment, PaymentProviderPaystack, "KYN-CANCELLED", mustMoney(t, 1), cancelledAt.Add(time.Minute),
	); !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("NewTransaction(cancelled) error = %v", err)
	}
}

func TestMoneyRejectsAmbiguousOrInvalidAmounts(t *testing.T) {
	for _, tt := range []struct {
		name     string
		amount   int64
		currency Currency
	}{
		{name: "negative", amount: -1, currency: CurrencyNGN},
		{name: "unsupported currency", amount: 100, currency: Currency("USD")},
		{name: "missing currency", amount: 100},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := NewMoney(tt.amount, tt.currency); !errors.Is(err, ErrInvalidModel) {
				t.Fatalf("NewMoney() error = %v", err)
			}
		})
	}
	zero, err := NewMoney(0, CurrencyNGN)
	if err != nil || !zero.IsZero() {
		t.Fatalf("zero money = %+v, %v", zero, err)
	}
}

func TestPaymentValidateRejectsBrokenSnapshots(t *testing.T) {
	valid := newTestPayment(t)
	paidAt := valid.UpdatedAt
	for _, tt := range []struct {
		name   string
		mutate func(*Payment)
	}{
		{name: "noncanonical ID", mutate: func(value *Payment) { value.ID = "11000000-0000-4000-8000-00000000000A" }},
		{name: "unsupported purpose", mutate: func(value *Payment) { value.Purpose = "academy-installment" }},
		{name: "currency mismatch", mutate: func(value *Payment) { value.AllocatedAmount.Currency = "USD" }},
		{name: "overallocated", mutate: func(value *Payment) { value.AllocatedAmount.MinorUnits = value.AmountDue.MinorUnits + 1 }},
		{name: "pending allocation", mutate: func(value *Payment) { value.AllocatedAmount.MinorUnits = 1 }},
		{name: "paid without amount", mutate: func(value *Payment) { value.Status, value.PaidAt = PaymentStatusPaid, &paidAt }},
		{name: "cancelled without reason", mutate: func(value *Payment) { value.Status, value.CancelledAt = PaymentStatusCancelled, &paidAt }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			candidate := valid
			tt.mutate(&candidate)
			if err := candidate.Validate(); !errors.Is(err, ErrInvalidModel) {
				t.Fatalf("Validate() error = %v", err)
			}
		})
	}
}

func TestTransactionSuccessValidatesProviderTruth(t *testing.T) {
	payment := newTestPayment(t)
	transaction := newTestTransaction(t, payment, mustMoney(t, 10_000_000))
	original := transaction

	for _, tt := range []struct {
		name      string
		provider  string
		channel   string
		settled   Money
		fee       Money
		settledAt time.Time
	}{
		{name: "amount mismatch", provider: "1", channel: "card", settled: mustMoney(t, 9_999_999), fee: mustMoney(t, 0), settledAt: transaction.UpdatedAt.Add(time.Minute)},
		{name: "fee exceeds amount", provider: "1", channel: "card", settled: transaction.Amount, fee: mustMoney(t, transaction.Amount.MinorUnits+1), settledAt: transaction.UpdatedAt.Add(time.Minute)},
		{name: "missing provider ID", channel: "card", settled: transaction.Amount, fee: mustMoney(t, 0), settledAt: transaction.UpdatedAt.Add(time.Minute)},
		{name: "noncanonical channel", provider: "1", channel: "Bank Transfer", settled: transaction.Amount, fee: mustMoney(t, 0), settledAt: transaction.UpdatedAt.Add(time.Minute)},
		{name: "time travel", provider: "1", channel: "card", settled: transaction.Amount, fee: mustMoney(t, 0), settledAt: transaction.UpdatedAt.Add(-time.Second)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			candidate := original
			if err := candidate.Succeed(tt.provider, tt.channel, tt.settled, tt.fee, tt.settledAt); !errors.Is(err, ErrInvalidModel) {
				t.Fatalf("Succeed() error = %v", err)
			}
			if candidate != original {
				t.Fatalf("failed success mutated transaction = %+v", candidate)
			}
		})
	}
}

func TestTransactionFailureIsSafeAndTerminal(t *testing.T) {
	payment := newTestPayment(t)
	transaction := newTestTransaction(t, payment, mustMoney(t, 10_000_000))
	failedAt := transaction.UpdatedAt.Add(time.Minute)
	if err := transaction.Fail("provider_declined", failedAt); err != nil {
		t.Fatalf("Fail() error = %v", err)
	}
	if transaction.Status != TransactionStatusFailed || transaction.FailedAt == nil ||
		transaction.FailureCode != "provider_declined" {
		t.Fatalf("failed transaction = %+v", transaction)
	}
	if _, err := transaction.NetAmount(); !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("NetAmount(failed) error = %v", err)
	}
	if err := transaction.Fail("again", failedAt.Add(time.Minute)); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("second Fail() error = %v", err)
	}
	if err := transaction.Succeed("1", "card", transaction.Amount, mustMoney(t, 0), failedAt.Add(time.Minute)); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("Succeed(failed) error = %v", err)
	}
}

func TestTransactionCreationEnforcesPaymentRemainderAndReference(t *testing.T) {
	payment := newTestPayment(t)
	for _, tt := range []struct {
		name      string
		provider  PaymentProvider
		reference string
		amount    Money
		createdAt time.Time
	}{
		{name: "unsupported provider", provider: "cash", reference: "REF-1", amount: mustMoney(t, 1), createdAt: payment.UpdatedAt},
		{name: "reference whitespace", provider: PaymentProviderPaystack, reference: "REF 1", amount: mustMoney(t, 1), createdAt: payment.UpdatedAt},
		{name: "zero amount", provider: PaymentProviderPaystack, reference: "REF-1", amount: mustMoney(t, 0), createdAt: payment.UpdatedAt},
		{name: "over remainder", provider: PaymentProviderPaystack, reference: "REF-1", amount: mustMoney(t, payment.AmountDue.MinorUnits+1), createdAt: payment.UpdatedAt},
		{name: "before payment", provider: PaymentProviderPaystack, reference: "REF-1", amount: mustMoney(t, 1), createdAt: payment.UpdatedAt.Add(-time.Second)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := NewTransaction(testTransactionID, payment, tt.provider, tt.reference, tt.amount, tt.createdAt); !errors.Is(err, ErrInvalidModel) {
				t.Fatalf("NewTransaction() error = %v", err)
			}
		})
	}
}

func TestReceiptRequiresSuccessfulTransactionAndInternalNumber(t *testing.T) {
	payment := newTestPayment(t)
	pending := newTestTransaction(t, payment, mustMoney(t, 10_000_000))
	if _, err := NewReceipt(testReceiptID, "KYN-2026-000001", pending, pending.UpdatedAt); !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("NewReceipt(pending) error = %v", err)
	}
	succeeded := succeedTestTransaction(t, pending)
	for _, tt := range []struct {
		name   string
		number string
		at     time.Time
	}{
		{name: "lowercase number", number: "kyn-2026-000001", at: succeeded.UpdatedAt},
		{name: "short number", number: "KYN-1", at: succeeded.UpdatedAt},
		{name: "before settlement", number: "KYN-2026-000001", at: succeeded.UpdatedAt.Add(-time.Second)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := NewReceipt(testReceiptID, tt.number, succeeded, tt.at); !errors.Is(err, ErrInvalidModel) {
				t.Fatalf("NewReceipt() error = %v", err)
			}
		})
	}
}

func TestAllocationRejectsWrongOrUnavailableFunds(t *testing.T) {
	payment := newTestPayment(t)
	pending := newTestTransaction(t, payment, mustMoney(t, 10_000_000))
	if _, err := payment.AllocateTransaction(testAllocationID, pending, pending.Amount, pending.UpdatedAt); !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("AllocateTransaction(pending) error = %v", err)
	}
	succeeded := succeedTestTransaction(t, pending)

	wrongPayment := newTestPayment(t)
	wrongPayment.ID = "11000000-0000-4000-8000-000000000099"
	if _, err := wrongPayment.AllocateTransaction(testAllocationID, succeeded, succeeded.Amount, succeeded.UpdatedAt); !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("AllocateTransaction(wrong payment) error = %v", err)
	}
	if _, err := payment.AllocateTransaction(
		testAllocationID, succeeded, mustMoney(t, succeeded.Amount.MinorUnits+1), succeeded.UpdatedAt,
	); !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("AllocateTransaction(over transaction) error = %v", err)
	}
	if _, err := payment.AllocateTransaction(
		testAllocationID, succeeded, succeeded.Amount, succeeded.UpdatedAt.Add(-time.Second),
	); !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("AllocateTransaction(before settlement) error = %v", err)
	}
}

func newTestPayment(t *testing.T) Payment {
	t.Helper()
	payment, err := NewPayment(
		testPaymentID,
		testPayerID,
		PaymentPurposeAcademyEnrollment,
		testSubjectID,
		mustMoney(t, 25_000_000),
		time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC),
	)
	if err != nil {
		t.Fatalf("NewPayment() error = %v", err)
	}
	return payment
}

func newTestTransaction(t *testing.T, payment Payment, amount Money) Transaction {
	t.Helper()
	transaction, err := NewTransaction(
		testTransactionID,
		payment,
		PaymentProviderPaystack,
		"KYN-ACADEMY-0001",
		amount,
		payment.UpdatedAt.Add(time.Minute),
	)
	if err != nil {
		t.Fatalf("NewTransaction() error = %v", err)
	}
	return transaction
}

func succeedTestTransaction(t *testing.T, transaction Transaction) Transaction {
	t.Helper()
	if err := transaction.Succeed(
		"4099260516",
		"card",
		transaction.Amount,
		mustMoney(t, 150_000),
		transaction.UpdatedAt.Add(time.Minute),
	); err != nil {
		t.Fatalf("Succeed() error = %v", err)
	}
	return transaction
}

func mustMoney(t *testing.T, minorUnits int64) Money {
	t.Helper()
	money, err := NewMoney(minorUnits, CurrencyNGN)
	if err != nil {
		t.Fatalf("NewMoney(%d) error = %v", minorUnits, err)
	}
	return money
}
