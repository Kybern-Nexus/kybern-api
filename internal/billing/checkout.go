package billing

import (
	"net/url"
	"time"
)

type CheckoutStatus string

const (
	CheckoutStatusActive      CheckoutStatus = "active"
	CheckoutStatusConsumed    CheckoutStatus = "consumed"
	CheckoutStatusInvalidated CheckoutStatus = "invalidated"
)

func (status CheckoutStatus) String() string { return string(status) }

func (status CheckoutStatus) valid() bool {
	return status == CheckoutStatusActive ||
		status == CheckoutStatusConsumed ||
		status == CheckoutStatusInvalidated
}

// CheckoutSession is provider adapter state for resuming a previously
// initialized checkout. It deliberately contains neither the provider secret
// key nor the customer's email address.
type CheckoutSession struct {
	PaymentID        PaymentID
	TransactionID    TransactionID
	Provider         PaymentProvider
	AuthorizationURL string
	AccessCode       string
	Status           CheckoutStatus
	ConsumedAt       *time.Time
	InvalidatedAt    *time.Time
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

func NewCheckoutSession(
	paymentID PaymentID,
	transactionID TransactionID,
	provider PaymentProvider,
	authorizationURL string,
	accessCode string,
	createdAt time.Time,
) (CheckoutSession, error) {
	session := CheckoutSession{
		PaymentID: paymentID, TransactionID: transactionID, Provider: provider,
		AuthorizationURL: authorizationURL, AccessCode: accessCode,
		Status: CheckoutStatusActive, CreatedAt: createdAt, UpdatedAt: createdAt,
	}
	if err := session.Validate(); err != nil {
		return CheckoutSession{}, err
	}
	return session, nil
}

func (session CheckoutSession) Validate() error {
	if err := validatePaymentID(session.PaymentID); err != nil {
		return err
	}
	if err := validateTransactionID(session.TransactionID); err != nil {
		return err
	}
	if session.Provider != PaymentProviderPaystack {
		return invalidField("checkout_provider", "is unsupported")
	}
	if err := validateCheckoutURL(session.AuthorizationURL); err != nil {
		return err
	}
	if err := validateExternalReference("checkout_access_code", session.AccessCode); err != nil {
		return err
	}
	if !session.Status.valid() {
		return invalidField("checkout_status", "is unsupported")
	}
	if err := validateTimeline(session.CreatedAt, session.UpdatedAt); err != nil {
		return err
	}
	if err := validateOptionalWithinTimeline("checkout_consumed_at", session.ConsumedAt, session.CreatedAt, session.UpdatedAt); err != nil {
		return err
	}
	if err := validateOptionalWithinTimeline("checkout_invalidated_at", session.InvalidatedAt, session.CreatedAt, session.UpdatedAt); err != nil {
		return err
	}
	switch session.Status {
	case CheckoutStatusActive:
		if session.ConsumedAt != nil || session.InvalidatedAt != nil {
			return invalidField("checkout_status", "conflicts with active fields")
		}
	case CheckoutStatusConsumed:
		if session.ConsumedAt == nil || session.InvalidatedAt != nil {
			return invalidField("checkout_status", "conflicts with consumed fields")
		}
	case CheckoutStatusInvalidated:
		if session.ConsumedAt != nil || session.InvalidatedAt == nil {
			return invalidField("checkout_status", "conflicts with invalidated fields")
		}
	}
	return nil
}

func validateCheckoutURL(value string) error {
	if err := validateText("authorization_url", value, true, 2048); err != nil {
		return err
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" ||
		parsed.User != nil || parsed.Fragment != "" {
		return invalidField("authorization_url", "must be an absolute HTTPS URL without credentials or fragment")
	}
	return nil
}

type PaymentInitialization struct {
	Payment         Payment
	Transaction     Transaction
	Checkout        CheckoutSession
	InstallmentPlan *InstallmentPlan
	Installments    []Installment
}

func (initialization PaymentInitialization) Validate() error {
	if err := initialization.Payment.Validate(); err != nil {
		return err
	}
	if err := initialization.Transaction.Validate(); err != nil {
		return err
	}
	if err := initialization.Checkout.Validate(); err != nil {
		return err
	}
	if initialization.Transaction.PaymentID != initialization.Payment.ID ||
		initialization.Checkout.PaymentID != initialization.Payment.ID ||
		initialization.Checkout.TransactionID != initialization.Transaction.ID ||
		initialization.Checkout.Provider != initialization.Transaction.Provider ||
		initialization.Transaction.ProviderReference == "" {
		return invalidField("payment_initialization", "contains inconsistent ownership")
	}
	if initialization.Transaction.Status != TransactionStatusPending ||
		initialization.Checkout.Status != CheckoutStatusActive {
		return invalidField("payment_initialization", "must contain an active checkout for a pending transaction")
	}
	if initialization.InstallmentPlan != nil {
		if !initialization.Transaction.Amount.Equal(initialization.InstallmentPlan.InitialAmount) {
			return invalidField("transaction_amount", "must equal the initial installment")
		}
		if err := validateNewInstallmentSchedule(*initialization.InstallmentPlan, initialization.Payment, initialization.Installments); err != nil {
			return err
		}
	} else if len(initialization.Installments) != 0 {
		return invalidField("installments", "require an installment plan")
	}
	return nil
}
