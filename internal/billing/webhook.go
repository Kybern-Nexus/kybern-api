package billing

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"
)

var (
	ErrWebhookUnavailable         = errors.New("billing webhook processing is unavailable")
	ErrWebhookInvalidSignature    = errors.New("invalid webhook signature")
	ErrWebhookInvalidPayload      = errors.New("invalid webhook payload")
	ErrWebhookTransactionNotFound = errors.New("webhook transaction not found")
	ErrWebhookTransactionConflict = errors.New("webhook conflicts with transaction")
	ErrWebhookRepositoryFailure   = errors.New("billing webhook repository operation failed")
)

const PaystackChargeSuccessEvent = "charge.success"

type PaystackWebhookEvent struct {
	Type                  string
	ProviderTransactionID string
	Reference             string
	Status                string
	Amount                Money
	Fee                   Money
	Channel               string
	PaidAt                time.Time
	PayloadSHA256         [sha256.Size]byte
	ReceivedAt            time.Time
}

func (event PaystackWebhookEvent) Supported() bool { return event.Type == PaystackChargeSuccessEvent }

func (event PaystackWebhookEvent) Validate() error {
	if !event.Supported() {
		if strings.TrimSpace(event.Type) == "" || len(event.Type) > 128 || event.ReceivedAt.IsZero() {
			return ErrWebhookInvalidPayload
		}
		return nil
	}
	if event.Status != "success" || event.ProviderTransactionID == "" || event.Reference == "" ||
		event.Channel == "" || event.PaidAt.IsZero() || event.ReceivedAt.IsZero() {
		return ErrWebhookInvalidPayload
	}
	if event.PaidAt.After(event.ReceivedAt.Add(5 * time.Minute)) {
		return fmt.Errorf("%w: paid_at is implausibly in the future", ErrWebhookInvalidPayload)
	}
	if event.PayloadSHA256 == ([sha256.Size]byte{}) {
		return fmt.Errorf("%w: payload digest is required", ErrWebhookInvalidPayload)
	}
	if err := validateExternalReference("provider_transaction_id", event.ProviderTransactionID); err != nil {
		return fmt.Errorf("%w: provider transaction", ErrWebhookInvalidPayload)
	}
	if err := validateExternalReference("provider_reference", event.Reference); err != nil {
		return fmt.Errorf("%w: reference", ErrWebhookInvalidPayload)
	}
	if err := validateCode("transaction_channel", event.Channel); err != nil {
		return fmt.Errorf("%w: channel", ErrWebhookInvalidPayload)
	}
	if err := validatePositiveMoney("settled_amount", event.Amount); err != nil {
		return fmt.Errorf("%w: amount", ErrWebhookInvalidPayload)
	}
	if err := event.Fee.Validate(); err != nil || event.Fee.Currency != event.Amount.Currency ||
		event.Fee.MinorUnits > event.Amount.MinorUnits {
		return fmt.Errorf("%w: fee", ErrWebhookInvalidPayload)
	}
	return nil
}

type WebhookProcessingResult struct {
	Outcome       string
	PaymentID     PaymentID
	TransactionID TransactionID
}

type PaystackWebhookStore interface {
	ProcessChargeSuccess(context.Context, PaystackWebhookEvent) (WebhookProcessingResult, error)
}

type PaystackWebhookService struct{ store PaystackWebhookStore }

func NewPaystackWebhookService(store PaystackWebhookStore) (*PaystackWebhookService, error) {
	if store == nil {
		return nil, ErrWebhookUnavailable
	}
	return &PaystackWebhookService{store: store}, nil
}

func (service *PaystackWebhookService) Process(
	ctx context.Context,
	event PaystackWebhookEvent,
) (WebhookProcessingResult, error) {
	if service == nil || service.store == nil {
		return WebhookProcessingResult{}, ErrWebhookUnavailable
	}
	if err := event.Validate(); err != nil {
		return WebhookProcessingResult{}, err
	}
	if !event.Supported() {
		return WebhookProcessingResult{Outcome: "ignored"}, nil
	}
	return service.store.ProcessChargeSuccess(ctx, event)
}
