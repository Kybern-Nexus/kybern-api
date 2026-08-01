package billing

import "time"

// Receipt is immutable proof of a successful collection. Its number is
// generated and owned by Kybern; it does not depend on a provider receipt field
// being present.
type Receipt struct {
	ID            ReceiptID
	Number        string
	PaymentID     PaymentID
	TransactionID TransactionID
	Amount        Money
	IssuedAt      time.Time
	CreatedAt     time.Time
}

func NewReceipt(id ReceiptID, number string, transaction Transaction, issuedAt time.Time) (Receipt, error) {
	if err := transaction.Validate(); err != nil {
		return Receipt{}, err
	}
	if transaction.Status != TransactionStatusSucceeded {
		return Receipt{}, invalidField("transaction_status", "must be succeeded before issuing a receipt")
	}
	if issuedAt.IsZero() {
		return Receipt{}, invalidField("issued_at", "is required")
	}
	if issuedAt.Before(transaction.UpdatedAt) {
		return Receipt{}, invalidField("issued_at", "must not precede transaction settlement")
	}
	receipt := Receipt{
		ID:            id,
		Number:        number,
		PaymentID:     transaction.PaymentID,
		TransactionID: transaction.ID,
		Amount:        transaction.Amount,
		IssuedAt:      issuedAt,
		CreatedAt:     issuedAt,
	}
	if err := receipt.Validate(); err != nil {
		return Receipt{}, err
	}
	return receipt, nil
}

func (receipt Receipt) Validate() error {
	if err := validateReceiptID(receipt.ID); err != nil {
		return err
	}
	if err := validateReceiptNumber(receipt.Number); err != nil {
		return err
	}
	if err := validatePaymentID(receipt.PaymentID); err != nil {
		return err
	}
	if err := validateTransactionID(receipt.TransactionID); err != nil {
		return err
	}
	if err := validatePositiveMoney("receipt_amount", receipt.Amount); err != nil {
		return err
	}
	if receipt.CreatedAt.IsZero() {
		return invalidField("created_at", "is required")
	}
	if receipt.IssuedAt.IsZero() {
		return invalidField("issued_at", "is required")
	}
	if !receipt.IssuedAt.Equal(receipt.CreatedAt) {
		return invalidField("issued_at", "must equal created_at")
	}
	return nil
}
