package billing

import (
	"context"
	"errors"
	"testing"
	"time"
)

const (
	initializationPaymentID     = "41000000-0000-4000-8000-000000000001"
	initializationTransactionID = "42000000-0000-4000-8000-000000000002"
	initializationPayerID       = "43000000-0000-4000-8000-000000000003"
	initializationSubjectID     = "44000000-0000-4000-8000-000000000004"
)

func TestPaymentInitializationCreatesProviderCheckoutAndPersistsIt(t *testing.T) {
	store := &initializationStoreStub{
		findPaymentErr:  ErrPaymentNotFound,
		findCheckoutErr: ErrCheckoutNotFound,
	}
	provider := &providerInitializerStub{}
	service, err := NewPaymentInitializationService(
		store,
		provider,
		&billingIDGeneratorStub{ids: []string{initializationPaymentID, initializationTransactionID}},
		fixedBillingClock{at: initializationTestTime()},
	)
	if err != nil {
		t.Fatalf("NewPaymentInitializationService() error = %v", err)
	}

	result, err := service.Initialize(context.Background(), InitializePaymentInput{
		PayerUserID: UserID(initializationPayerID), SubjectID: SubjectID(initializationSubjectID),
		CustomerEmail: "Applicant@Example.com", AmountDue: mustInitializationMoney(t, 25_000_000),
	})
	if err != nil {
		t.Fatalf("Initialize() error = %v", err)
	}
	if provider.calls != 1 || provider.request.CustomerEmail != "applicant@example.com" ||
		provider.request.Amount.MinorUnits != 25_000_000 ||
		provider.request.Reference != "KYN-42000000-0000-4000-8000-000000000002" {
		t.Fatalf("provider request = %+v, calls = %d", provider.request, provider.calls)
	}
	if result.Payment.ID != PaymentID(initializationPaymentID) ||
		result.Transaction.ID != TransactionID(initializationTransactionID) ||
		result.Checkout.AccessCode != "resume_checkout_001" || store.saved.Transaction.ID != result.Transaction.ID {
		t.Fatalf("stored initialization = %+v", result)
	}
}

func TestInstallmentInitializationChargesOnlyServerDerivedCollectionAmount(t *testing.T) {
	store := &initializationStoreStub{findPaymentErr: ErrPaymentNotFound, findCheckoutErr: ErrCheckoutNotFound}
	provider := &providerInitializerStub{}
	service, err := NewPaymentInitializationService(
		store,
		provider,
		&billingIDGeneratorStub{ids: []string{
			initializationPaymentID, initializationTransactionID,
			"45000000-0000-4000-8000-000000000005",
			"46000000-0000-4000-8000-000000000006",
			"47000000-0000-4000-8000-000000000007",
			"48000000-0000-4000-8000-000000000008",
		}},
		fixedBillingClock{at: initializationTestTime()},
	)
	if err != nil {
		t.Fatalf("NewPaymentInitializationService() error = %v", err)
	}
	initial := mustInitializationMoney(t, 10_000_000)
	result, err := service.Initialize(context.Background(), InitializePaymentInput{
		PayerUserID: UserID(initializationPayerID), SubjectID: SubjectID(initializationSubjectID),
		CustomerEmail: "applicant@example.com", AmountDue: mustInitializationMoney(t, 25_000_000),
		CollectionAmount: initial,
		InstallmentTerms: &InstallmentPlanTerms{
			InitialAmount: initial, Count: 3, IntervalDays: 30, GraceDays: 3,
			CohortStartsAt: initializationTestTime().Add(24 * time.Hour),
		},
	})
	if err != nil {
		t.Fatalf("Initialize() error = %v", err)
	}
	if provider.request.Amount.MinorUnits != 10_000_000 || result.Transaction.Amount.MinorUnits != 10_000_000 ||
		result.Payment.AmountDue.MinorUnits != 25_000_000 {
		t.Fatalf("provider/transaction/obligation amounts = %d/%d/%d", provider.request.Amount.MinorUnits, result.Transaction.Amount.MinorUnits, result.Payment.AmountDue.MinorUnits)
	}
	invalid := result
	invalid.Transaction.Amount.MinorUnits++
	if err := invalid.Validate(); !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("mismatched initial transaction error = %v", err)
	}
	invalid = result
	invalid.Installments[1].CumulativeDueMinor++
	if err := invalid.Validate(); !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("mismatched schedule cumulative error = %v", err)
	}
}

func TestPaymentInitializationReusesActiveCheckoutWithoutCallingProvider(t *testing.T) {
	existing := newTestPaymentInitialization(t)
	store := &initializationStoreStub{payment: existing.Payment, checkout: existing}
	provider := &providerInitializerStub{}
	service, err := NewPaymentInitializationService(
		store, provider, &billingIDGeneratorStub{}, fixedBillingClock{at: initializationTestTime()},
	)
	if err != nil {
		t.Fatalf("NewPaymentInitializationService() error = %v", err)
	}
	result, err := service.Initialize(context.Background(), InitializePaymentInput{
		PayerUserID: existing.Payment.PayerUserID, SubjectID: existing.Payment.SubjectID,
		CustomerEmail: "applicant@example.com", AmountDue: existing.Payment.AmountDue,
	})
	if err != nil {
		t.Fatalf("Initialize() error = %v", err)
	}
	if provider.calls != 0 || store.saveCalls != 0 || result.Checkout.AccessCode != existing.Checkout.AccessCode {
		t.Fatalf("reused checkout = %+v, provider calls = %d, saves = %d", result, provider.calls, store.saveCalls)
	}
}

func TestPaymentInitializationRejectsConflictingObligationBeforeProviderCall(t *testing.T) {
	existing := newTestPaymentInitialization(t)
	store := &initializationStoreStub{payment: existing.Payment, findCheckoutErr: ErrCheckoutNotFound}
	provider := &providerInitializerStub{}
	service, err := NewPaymentInitializationService(
		store, provider, &billingIDGeneratorStub{}, fixedBillingClock{at: initializationTestTime()},
	)
	if err != nil {
		t.Fatalf("NewPaymentInitializationService() error = %v", err)
	}
	_, err = service.Initialize(context.Background(), InitializePaymentInput{
		PayerUserID: existing.Payment.PayerUserID, SubjectID: existing.Payment.SubjectID,
		CustomerEmail: "applicant@example.com", AmountDue: mustInitializationMoney(t, 30_000_000),
	})
	if !errors.Is(err, ErrPaymentInitializationConflict) || provider.calls != 0 {
		t.Fatalf("Initialize() error/calls = %v/%d", err, provider.calls)
	}
}

func TestPaymentInitializationPropagatesSanitizedProviderFailure(t *testing.T) {
	store := &initializationStoreStub{findPaymentErr: ErrPaymentNotFound, findCheckoutErr: ErrCheckoutNotFound}
	provider := &providerInitializerStub{err: ErrPaymentProviderUnavailable}
	service, err := NewPaymentInitializationService(
		store,
		provider,
		&billingIDGeneratorStub{ids: []string{initializationPaymentID, initializationTransactionID}},
		fixedBillingClock{at: initializationTestTime()},
	)
	if err != nil {
		t.Fatalf("NewPaymentInitializationService() error = %v", err)
	}
	_, err = service.Initialize(context.Background(), InitializePaymentInput{
		PayerUserID: UserID(initializationPayerID), SubjectID: SubjectID(initializationSubjectID),
		CustomerEmail: "applicant@example.com", AmountDue: mustInitializationMoney(t, 25_000_000),
	})
	if !errors.Is(err, ErrPaymentProviderUnavailable) || store.saveCalls != 0 {
		t.Fatalf("Initialize() error/saves = %v/%d", err, store.saveCalls)
	}
}

func TestCheckoutSessionRejectsNonHTTPSAuthorizationURL(t *testing.T) {
	_, err := NewCheckoutSession(
		PaymentID(initializationPaymentID), TransactionID(initializationTransactionID),
		PaymentProviderPaystack, "http://checkout.paystack.com/unsafe", "access", initializationTestTime(),
	)
	if !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("NewCheckoutSession() error = %v", err)
	}
}

type initializationStoreStub struct {
	payment         Payment
	findPaymentErr  error
	checkout        PaymentInitialization
	findCheckoutErr error
	saved           PaymentInitialization
	saveErr         error
	saveCalls       int
}

func (stub *initializationStoreStub) FindPaymentBySubject(
	context.Context,
	PaymentPurpose,
	SubjectID,
) (Payment, error) {
	return stub.payment, stub.findPaymentErr
}

func (stub *initializationStoreStub) FindReusableCheckout(
	context.Context,
	PaymentID,
) (PaymentInitialization, error) {
	return stub.checkout, stub.findCheckoutErr
}

func (stub *initializationStoreStub) SaveInitializedCheckout(
	_ context.Context,
	initialization PaymentInitialization,
) (PaymentInitialization, error) {
	stub.saveCalls++
	stub.saved = initialization
	if stub.saveErr != nil {
		return PaymentInitialization{}, stub.saveErr
	}
	return initialization, nil
}

type providerInitializerStub struct {
	request ProviderInitializationRequest
	result  ProviderInitialization
	err     error
	calls   int
}

func (stub *providerInitializerStub) Initialize(
	_ context.Context,
	request ProviderInitializationRequest,
) (ProviderInitialization, error) {
	stub.calls++
	stub.request = request
	if stub.err != nil {
		return ProviderInitialization{}, stub.err
	}
	if stub.result.Reference == "" {
		return ProviderInitialization{
			AuthorizationURL: "https://checkout.paystack.com/resume_checkout_001",
			AccessCode:       "resume_checkout_001", Reference: request.Reference,
		}, nil
	}
	return stub.result, nil
}

type billingIDGeneratorStub struct {
	ids []string
}

func (stub *billingIDGeneratorStub) NewID() (string, error) {
	if len(stub.ids) == 0 {
		return "", errors.New("no ID configured")
	}
	id := stub.ids[0]
	stub.ids = stub.ids[1:]
	return id, nil
}

type fixedBillingClock struct{ at time.Time }

func (clock fixedBillingClock) Now() time.Time { return clock.at }

func newTestPaymentInitialization(t *testing.T) PaymentInitialization {
	t.Helper()
	at := initializationTestTime()
	payment, err := NewPayment(
		PaymentID(initializationPaymentID), UserID(initializationPayerID),
		PaymentPurposeAcademyEnrollment, SubjectID(initializationSubjectID),
		mustInitializationMoney(t, 25_000_000), at,
	)
	if err != nil {
		t.Fatalf("NewPayment() error = %v", err)
	}
	transaction, err := NewTransaction(
		TransactionID(initializationTransactionID), payment, PaymentProviderPaystack,
		"KYN-42000000-0000-4000-8000-000000000002", payment.AmountDue, at,
	)
	if err != nil {
		t.Fatalf("NewTransaction() error = %v", err)
	}
	checkout, err := NewCheckoutSession(
		payment.ID, transaction.ID, transaction.Provider,
		"https://checkout.paystack.com/resume_checkout_001", "resume_checkout_001", at,
	)
	if err != nil {
		t.Fatalf("NewCheckoutSession() error = %v", err)
	}
	return PaymentInitialization{Payment: payment, Transaction: transaction, Checkout: checkout}
}

func mustInitializationMoney(t *testing.T, minor int64) Money {
	t.Helper()
	money, err := NewMoney(minor, CurrencyNGN)
	if err != nil {
		t.Fatalf("NewMoney() error = %v", err)
	}
	return money
}

func initializationTestTime() time.Time {
	return time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
}
