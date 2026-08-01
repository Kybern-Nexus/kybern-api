package billing

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
)

const (
	PaymentReceivedEventType = "billing.payment.received.v1"
	paymentEventVersion      = 1
	paymentEventSource       = "kybern-api/billing"
)

type PaymentReceivedEventPayload struct {
	PaymentID           PaymentID      `json:"paymentId"`
	TransactionID       TransactionID  `json:"transactionId"`
	ReceiptID           ReceiptID      `json:"receiptId"`
	AllocationID        AllocationID   `json:"allocationId"`
	PayerUserID         UserID         `json:"payerUserId"`
	Purpose             PaymentPurpose `json:"purpose"`
	SubjectID           SubjectID      `json:"subjectId"`
	AmountReceivedMinor int64          `json:"amountReceivedMinor"`
	AmountDueMinor      int64          `json:"amountDueMinor"`
	AllocatedMinor      int64          `json:"allocatedMinor"`
	Currency            Currency       `json:"currency"`
	PaymentStatus       PaymentStatus  `json:"paymentStatus"`
	ReceivedAt          time.Time      `json:"receivedAt"`
}

func NewPaymentReceivedEvent(
	payment Payment,
	transaction Transaction,
	receipt Receipt,
	allocation Allocation,
) (outbox.Event, error) {
	if err := payment.Validate(); err != nil {
		return outbox.Event{}, err
	}
	if err := transaction.Validate(); err != nil {
		return outbox.Event{}, err
	}
	if err := receipt.Validate(); err != nil {
		return outbox.Event{}, err
	}
	if err := allocation.Validate(); err != nil {
		return outbox.Event{}, err
	}
	if transaction.Status != TransactionStatusSucceeded || transaction.SucceededAt == nil ||
		(payment.Status != PaymentStatusPartiallyPaid && payment.Status != PaymentStatusPaid) ||
		transaction.PaymentID != payment.ID || receipt.PaymentID != payment.ID ||
		receipt.TransactionID != transaction.ID || allocation.PaymentID != payment.ID ||
		allocation.TransactionID != transaction.ID || !receipt.Amount.Equal(transaction.Amount) ||
		!allocation.Amount.Equal(transaction.Amount) {
		return outbox.Event{}, invalidField("payment_received_event", "contains inconsistent settlement state")
	}
	receivedAt := transaction.SucceededAt.UTC().Truncate(time.Microsecond)
	payload := PaymentReceivedEventPayload{
		PaymentID: payment.ID, TransactionID: transaction.ID,
		ReceiptID: receipt.ID, AllocationID: allocation.ID,
		PayerUserID: payment.PayerUserID, Purpose: payment.Purpose, SubjectID: payment.SubjectID,
		AmountReceivedMinor: transaction.Amount.MinorUnits,
		AmountDueMinor:      payment.AmountDue.MinorUnits, AllocatedMinor: payment.AllocatedAmount.MinorUnits,
		Currency: transaction.Amount.Currency, PaymentStatus: payment.Status,
		ReceivedAt: receivedAt,
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return outbox.Event{}, fmt.Errorf("encode payment received event: %w", err)
	}
	return outbox.Event{
		Type: PaymentReceivedEventType, Version: paymentEventVersion,
		Source: paymentEventSource, Subject: string(payment.ID),
		Payload: encoded, OccurredAt: receivedAt,
	}, nil
}
