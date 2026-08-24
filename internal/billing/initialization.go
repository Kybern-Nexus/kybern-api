package billing

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"
	"time"

	"github.com/google/uuid"
)

var (
	ErrPaymentInitializationUnavailable = errors.New("billing payment initialization is unavailable")
	ErrPaymentInitializationConflict    = errors.New("billing payment initialization conflicts with current state")
	ErrPaymentNotFound                  = errors.New("billing payment not found")
	ErrCheckoutNotFound                 = errors.New("billing checkout session not found")
	ErrPaymentRepositoryFailure         = errors.New("billing payment repository operation failed")
	ErrPaymentProviderUnavailable       = errors.New("payment provider is unavailable")
	ErrPaymentProviderRejected          = errors.New("payment provider rejected initialization")
	ErrPaymentProviderProtocol          = errors.New("payment provider returned an invalid response")
)

type PaymentInitializationStore interface {
	FindPaymentBySubject(context.Context, PaymentPurpose, SubjectID) (Payment, error)
	FindReusableCheckout(context.Context, PaymentID) (PaymentInitialization, error)
	SaveInitializedCheckout(context.Context, PaymentInitialization) (PaymentInitialization, error)
}

type InstallmentCollectionStore interface {
	FindNextInstallmentCollection(context.Context, PaymentID) (Money, error)
}

type ProviderInitializationRequest struct {
	CustomerEmail string
	Amount        Money
	Reference     string
	PaymentID     PaymentID
	Purpose       PaymentPurpose
	SubjectID     SubjectID
}

type ProviderInitialization struct {
	AuthorizationURL string
	AccessCode       string
	Reference        string
}

type PaymentProviderInitializer interface {
	Initialize(context.Context, ProviderInitializationRequest) (ProviderInitialization, error)
}

type BillingIDGenerator interface {
	NewID() (string, error)
}

type BillingClock interface {
	Now() time.Time
}

type InitializePaymentInput struct {
	PayerUserID      UserID
	SubjectID        SubjectID
	CustomerEmail    string
	AmountDue        Money
	CollectionAmount Money
	InstallmentTerms *InstallmentPlanTerms
}

type InitializeNextInstallmentInput struct {
	PayerUserID   UserID
	SubjectID     SubjectID
	CustomerEmail string
}

func (service *PaymentInitializationService) InitializeNextInstallment(ctx context.Context, input InitializeNextInstallmentInput) (PaymentInitialization, error) {
	store, ok := service.store.(InstallmentCollectionStore)
	if !ok {
		return PaymentInitialization{}, ErrPaymentInitializationUnavailable
	}
	payment, err := service.store.FindPaymentBySubject(ctx, PaymentPurposeAcademyEnrollment, input.SubjectID)
	if err != nil {
		return PaymentInitialization{}, err
	}
	if payment.PayerUserID != input.PayerUserID || payment.Status != PaymentStatusPartiallyPaid {
		return PaymentInitialization{}, ErrPaymentInitializationConflict
	}
	collection, err := store.FindNextInstallmentCollection(ctx, payment.ID)
	if err != nil {
		return PaymentInitialization{}, err
	}
	return service.Initialize(ctx, InitializePaymentInput{PayerUserID: input.PayerUserID, SubjectID: input.SubjectID, CustomerEmail: input.CustomerEmail, AmountDue: payment.AmountDue, CollectionAmount: collection})
}

type PaymentInitializationService struct {
	store    PaymentInitializationStore
	provider PaymentProviderInitializer
	ids      BillingIDGenerator
	clock    BillingClock
}

func NewPaymentInitializationService(
	store PaymentInitializationStore,
	provider PaymentProviderInitializer,
	ids BillingIDGenerator,
	clock BillingClock,
) (*PaymentInitializationService, error) {
	service := &PaymentInitializationService{store: store, provider: provider, ids: ids, clock: clock}
	if err := service.available(); err != nil {
		return nil, err
	}
	return service, nil
}

func (service *PaymentInitializationService) Initialize(
	ctx context.Context,
	input InitializePaymentInput,
) (PaymentInitialization, error) {
	if err := service.available(); err != nil {
		return PaymentInitialization{}, err
	}
	if err := validateUserID(input.PayerUserID); err != nil {
		return PaymentInitialization{}, err
	}
	if err := validateSubjectID(input.SubjectID); err != nil {
		return PaymentInitialization{}, err
	}
	if err := validatePositiveMoney("amount_due", input.AmountDue); err != nil {
		return PaymentInitialization{}, err
	}
	collection := input.CollectionAmount
	if collection.IsZero() {
		collection = input.AmountDue
	}
	if err := validatePositiveMoney("collection_amount", collection); err != nil {
		return PaymentInitialization{}, err
	}
	if err := validateSameCurrency("collection_amount", input.AmountDue, collection); err != nil {
		return PaymentInitialization{}, err
	}
	if collection.MinorUnits > input.AmountDue.MinorUnits {
		return PaymentInitialization{}, invalidField("collection_amount", "must not exceed amount_due")
	}
	if input.InstallmentTerms != nil {
		if err := input.InstallmentTerms.Validate(input.AmountDue); err != nil {
			return PaymentInitialization{}, err
		}
		if !collection.Equal(input.InstallmentTerms.InitialAmount) {
			return PaymentInitialization{}, invalidField("collection_amount", "must equal the initial installment")
		}
	}
	email, err := normalizeCheckoutEmail(input.CustomerEmail)
	if err != nil {
		return PaymentInitialization{}, err
	}

	payment, err := service.store.FindPaymentBySubject(ctx, PaymentPurposeAcademyEnrollment, input.SubjectID)
	if errors.Is(err, ErrPaymentNotFound) {
		payment, err = service.newPayment(input)
	}
	if err != nil {
		return PaymentInitialization{}, service.storeFailure("find payment obligation", err)
	}
	if payment.PayerUserID != input.PayerUserID || !payment.AmountDue.Equal(input.AmountDue) ||
		payment.Purpose != PaymentPurposeAcademyEnrollment || payment.SubjectID != input.SubjectID {
		return PaymentInitialization{}, ErrPaymentInitializationConflict
	}
	if payment.Status != PaymentStatusPending && payment.Status != PaymentStatusPartiallyPaid {
		return PaymentInitialization{}, ErrPaymentInitializationConflict
	}

	existing, err := service.store.FindReusableCheckout(ctx, payment.ID)
	if err == nil {
		if validateErr := existing.Validate(); validateErr != nil {
			return PaymentInitialization{}, service.storeFailure("validate reusable checkout", validateErr)
		}
		if !existing.Transaction.Amount.Equal(collection) {
			return PaymentInitialization{}, ErrPaymentInitializationConflict
		}
		return existing, nil
	}
	if !errors.Is(err, ErrCheckoutNotFound) {
		return PaymentInitialization{}, service.storeFailure("find reusable checkout", err)
	}

	remaining, err := payment.RemainingAmount()
	if err != nil {
		return PaymentInitialization{}, err
	}
	if collection.MinorUnits > remaining.MinorUnits {
		return PaymentInitialization{}, ErrPaymentInitializationConflict
	}
	transactionID, err := service.newID("transaction_id")
	if err != nil {
		return PaymentInitialization{}, err
	}
	now := service.clock.Now().UTC()
	reference := paystackReference(transactionID)
	transaction, err := NewTransaction(
		TransactionID(transactionID), payment, PaymentProviderPaystack, reference, collection, now,
	)
	if err != nil {
		return PaymentInitialization{}, err
	}
	providerResult, err := service.provider.Initialize(ctx, ProviderInitializationRequest{
		CustomerEmail: email, Amount: collection, Reference: reference,
		PaymentID: payment.ID, Purpose: payment.Purpose, SubjectID: payment.SubjectID,
	})
	if err != nil {
		return PaymentInitialization{}, err
	}
	if providerResult.Reference != reference {
		return PaymentInitialization{}, ErrPaymentProviderProtocol
	}
	checkout, err := NewCheckoutSession(
		payment.ID, transaction.ID, transaction.Provider,
		providerResult.AuthorizationURL, providerResult.AccessCode, now,
	)
	if err != nil {
		return PaymentInitialization{}, fmt.Errorf("%w: %v", ErrPaymentProviderProtocol, err)
	}
	initialization := PaymentInitialization{Payment: payment, Transaction: transaction, Checkout: checkout}
	if input.InstallmentTerms != nil {
		planID, idErr := service.newID("installment_plan_id")
		if idErr != nil {
			return PaymentInitialization{}, idErr
		}
		ids := make([]InstallmentID, input.InstallmentTerms.Count)
		for index := range ids {
			value, generateErr := service.newID("installment_id")
			if generateErr != nil {
				return PaymentInitialization{}, generateErr
			}
			ids[index] = InstallmentID(value)
		}
		plan, installments, planErr := NewInstallmentPlan(InstallmentPlanID(planID), payment, *input.InstallmentTerms, ids, now)
		if planErr != nil {
			return PaymentInitialization{}, planErr
		}
		initialization.InstallmentPlan, initialization.Installments = &plan, installments
	}
	if err := initialization.Validate(); err != nil {
		return PaymentInitialization{}, err
	}
	stored, err := service.store.SaveInitializedCheckout(ctx, initialization)
	if err != nil {
		return PaymentInitialization{}, service.storeFailure("save initialized checkout", err)
	}
	return stored, nil
}

func (service *PaymentInitializationService) newPayment(input InitializePaymentInput) (Payment, error) {
	id, err := service.newID("payment_id")
	if err != nil {
		return Payment{}, err
	}
	return NewPayment(
		PaymentID(id), input.PayerUserID, PaymentPurposeAcademyEnrollment,
		input.SubjectID, input.AmountDue, service.clock.Now().UTC(),
	)
}

func (service *PaymentInitializationService) newID(field string) (string, error) {
	id, err := service.ids.NewID()
	if err != nil {
		return "", fmt.Errorf("%w: generate %s", ErrPaymentInitializationUnavailable, field)
	}
	if err := validateUUID(field, id); err != nil {
		return "", err
	}
	return id, nil
}

func (service *PaymentInitializationService) available() error {
	if service == nil || service.store == nil || service.provider == nil || service.ids == nil || service.clock == nil {
		return ErrPaymentInitializationUnavailable
	}
	return nil
}

func (service *PaymentInitializationService) storeFailure(operation string, err error) error {
	if errors.Is(err, ErrPaymentNotFound) || errors.Is(err, ErrCheckoutNotFound) ||
		errors.Is(err, ErrPaymentInitializationConflict) || errors.Is(err, ErrInvalidModel) ||
		errors.Is(err, ErrInvalidTransition) || errors.Is(err, ErrPaymentRepositoryFailure) {
		return err
	}
	return fmt.Errorf("%w: %s", ErrPaymentInitializationUnavailable, operation)
}

func normalizeCheckoutEmail(value string) (string, error) {
	candidate := strings.TrimSpace(value)
	if candidate == "" || len(candidate) > 254 {
		return "", invalidField("customer_email", "must be a valid bare address")
	}
	address, err := mail.ParseAddress(candidate)
	if err != nil || address.Address != candidate {
		return "", invalidField("customer_email", "must be a valid bare address")
	}
	return strings.ToLower(candidate), nil
}

func paystackReference(transactionID string) string {
	return "KYN-" + strings.ToUpper(transactionID)
}

type randomBillingIDGenerator struct{}

func (randomBillingIDGenerator) NewID() (string, error) {
	id, err := uuid.NewRandom()
	if err != nil {
		return "", err
	}
	return id.String(), nil
}

type utcBillingClock struct{}

func (utcBillingClock) Now() time.Time { return time.Now().UTC() }
