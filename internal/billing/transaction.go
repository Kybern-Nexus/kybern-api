package billing

import "time"

type PaymentProvider string

const (
	PaymentProviderPaystack PaymentProvider = "paystack"
	PaymentProviderManual   PaymentProvider = "manual"
)

func (provider PaymentProvider) String() string { return string(provider) }

func (provider PaymentProvider) valid() bool {
	return provider == PaymentProviderPaystack || provider == PaymentProviderManual
}

type TransactionStatus string

const (
	TransactionStatusPending   TransactionStatus = "pending"
	TransactionStatusSucceeded TransactionStatus = "succeeded"
	TransactionStatusFailed    TransactionStatus = "failed"
)

func (status TransactionStatus) String() string { return string(status) }

func (status TransactionStatus) valid() bool {
	switch status {
	case TransactionStatusPending, TransactionStatusSucceeded, TransactionStatusFailed:
		return true
	default:
		return false
	}
}

// Transaction is one provider or manual collection attempt. Provider IDs are
// opaque text so gateways with unsigned 64-bit or non-numeric identifiers can
// be represented without lossy conversion.
type Transaction struct {
	ID                    TransactionID
	PaymentID             PaymentID
	Provider              PaymentProvider
	ProviderReference     string
	ProviderTransactionID string
	Channel               string
	Amount                Money
	Fee                   Money
	Status                TransactionStatus
	StatusChangedAt       time.Time
	SucceededAt           *time.Time
	FailedAt              *time.Time
	FailureCode           string
	CreatedAt             time.Time
	UpdatedAt             time.Time
}

func NewTransaction(
	id TransactionID,
	payment Payment,
	provider PaymentProvider,
	providerReference string,
	amount Money,
	createdAt time.Time,
) (Transaction, error) {
	if err := payment.Validate(); err != nil {
		return Transaction{}, err
	}
	if payment.Status != PaymentStatusPending && payment.Status != PaymentStatusPartiallyPaid {
		return Transaction{}, invalidField("payment_status", "must accept collection attempts")
	}
	if err := validatePositiveMoney("transaction_amount", amount); err != nil {
		return Transaction{}, err
	}
	if err := validateSameCurrency("transaction_amount", payment.AmountDue, amount); err != nil {
		return Transaction{}, err
	}
	remaining, err := payment.RemainingAmount()
	if err != nil {
		return Transaction{}, err
	}
	if amount.MinorUnits > remaining.MinorUnits {
		return Transaction{}, invalidField("transaction_amount", "must not exceed payment remainder")
	}
	if createdAt.Before(payment.UpdatedAt) {
		return Transaction{}, invalidField("created_at", "must not precede the payment")
	}
	transaction := Transaction{
		ID:                id,
		PaymentID:         payment.ID,
		Provider:          provider,
		ProviderReference: providerReference,
		Amount:            amount,
		Fee:               Money{Currency: amount.Currency},
		Status:            TransactionStatusPending,
		StatusChangedAt:   createdAt,
		CreatedAt:         createdAt,
		UpdatedAt:         createdAt,
	}
	if err := transaction.Validate(); err != nil {
		return Transaction{}, err
	}
	return transaction, nil
}

func (transaction Transaction) Validate() error {
	if err := validateTransactionID(transaction.ID); err != nil {
		return err
	}
	if err := validatePaymentID(transaction.PaymentID); err != nil {
		return err
	}
	if !transaction.Provider.valid() {
		return invalidField("payment_provider", "is unsupported")
	}
	if err := validateExternalReference("provider_reference", transaction.ProviderReference); err != nil {
		return err
	}
	if err := validatePositiveMoney("transaction_amount", transaction.Amount); err != nil {
		return err
	}
	if err := transaction.Fee.Validate(); err != nil {
		return err
	}
	if err := validateSameCurrency("transaction_fee", transaction.Amount, transaction.Fee); err != nil {
		return err
	}
	if transaction.Fee.MinorUnits > transaction.Amount.MinorUnits {
		return invalidField("transaction_fee", "must not exceed transaction amount")
	}
	if !transaction.Status.valid() {
		return invalidField("transaction_status", "is unsupported")
	}
	if err := validateTimeline(transaction.CreatedAt, transaction.UpdatedAt); err != nil {
		return err
	}
	if err := validateWithinTimeline("status_changed_at", transaction.StatusChangedAt, transaction.CreatedAt, transaction.UpdatedAt); err != nil {
		return err
	}
	if err := validateOptionalWithinTimeline("succeeded_at", transaction.SucceededAt, transaction.CreatedAt, transaction.UpdatedAt); err != nil {
		return err
	}
	if err := validateOptionalWithinTimeline("failed_at", transaction.FailedAt, transaction.CreatedAt, transaction.UpdatedAt); err != nil {
		return err
	}

	switch transaction.Status {
	case TransactionStatusPending:
		if transaction.ProviderTransactionID != "" || transaction.Channel != "" || !transaction.Fee.IsZero() ||
			transaction.SucceededAt != nil || transaction.FailedAt != nil || transaction.FailureCode != "" {
			return invalidField("transaction_status", "conflicts with pending fields")
		}
	case TransactionStatusSucceeded:
		if err := validateExternalReference("provider_transaction_id", transaction.ProviderTransactionID); err != nil {
			return err
		}
		if err := validateCode("transaction_channel", transaction.Channel); err != nil {
			return err
		}
		if transaction.SucceededAt == nil || transaction.FailedAt != nil || transaction.FailureCode != "" {
			return invalidField("transaction_status", "conflicts with success fields")
		}
	case TransactionStatusFailed:
		if transaction.ProviderTransactionID != "" || transaction.Channel != "" || !transaction.Fee.IsZero() ||
			transaction.SucceededAt != nil || transaction.FailedAt == nil {
			return invalidField("transaction_status", "conflicts with failure fields")
		}
		if err := validateCode("failure_code", transaction.FailureCode); err != nil {
			return err
		}
	}
	return nil
}

func (transaction *Transaction) Succeed(
	providerTransactionID string,
	channel string,
	settledAmount Money,
	fee Money,
	at time.Time,
) error {
	if transaction == nil {
		return invalidField("transaction", "is required")
	}
	if err := transaction.Validate(); err != nil {
		return err
	}
	if transaction.Status != TransactionStatusPending {
		return invalidTransition("transaction", transaction.Status, TransactionStatusSucceeded)
	}
	if !settledAmount.Equal(transaction.Amount) {
		return invalidField("settled_amount", "must equal transaction amount")
	}
	if err := fee.Validate(); err != nil {
		return err
	}
	if err := validateSameCurrency("transaction_fee", transaction.Amount, fee); err != nil {
		return err
	}
	if fee.MinorUnits > transaction.Amount.MinorUnits {
		return invalidField("transaction_fee", "must not exceed transaction amount")
	}
	if err := validateExternalReference("provider_transaction_id", providerTransactionID); err != nil {
		return err
	}
	if err := validateCode("transaction_channel", channel); err != nil {
		return err
	}
	if err := validateMutationTime(at, transaction.UpdatedAt); err != nil {
		return err
	}
	candidate := *transaction
	candidate.ProviderTransactionID = providerTransactionID
	candidate.Channel = channel
	candidate.Fee = fee
	candidate.Status = TransactionStatusSucceeded
	candidate.StatusChangedAt = at
	candidate.SucceededAt = &at
	candidate.UpdatedAt = at
	if err := candidate.Validate(); err != nil {
		return err
	}
	*transaction = candidate
	return nil
}

func (transaction *Transaction) Fail(code string, at time.Time) error {
	if transaction == nil {
		return invalidField("transaction", "is required")
	}
	if err := transaction.Validate(); err != nil {
		return err
	}
	if transaction.Status != TransactionStatusPending {
		return invalidTransition("transaction", transaction.Status, TransactionStatusFailed)
	}
	if err := validateCode("failure_code", code); err != nil {
		return err
	}
	if err := validateMutationTime(at, transaction.UpdatedAt); err != nil {
		return err
	}
	candidate := *transaction
	candidate.Status = TransactionStatusFailed
	candidate.StatusChangedAt = at
	candidate.FailedAt = &at
	candidate.FailureCode = code
	candidate.UpdatedAt = at
	if err := candidate.Validate(); err != nil {
		return err
	}
	*transaction = candidate
	return nil
}

func (transaction Transaction) NetAmount() (Money, error) {
	if err := transaction.Validate(); err != nil {
		return Money{}, err
	}
	if transaction.Status != TransactionStatusSucceeded {
		return Money{}, invalidField("transaction_status", "must be succeeded before net amount is final")
	}
	return Money{
		MinorUnits: transaction.Amount.MinorUnits - transaction.Fee.MinorUnits,
		Currency:   transaction.Amount.Currency,
	}, nil
}
