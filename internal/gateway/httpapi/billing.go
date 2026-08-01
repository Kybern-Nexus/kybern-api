package httpapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"

	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/billing/paystack"
)

const paystackWebhookPath = "/v1/billing/webhooks/paystack"

type PaystackWebhookVerifier interface {
	Verify(signature string, body []byte) (billing.PaystackWebhookEvent, error)
}

type PaystackWebhookProcessor interface {
	Process(context.Context, billing.PaystackWebhookEvent) (billing.WebhookProcessingResult, error)
}

type BillingWebhookTelemetry interface {
	RecordBillingWebhook(context.Context, string, string)
}

type BillingAPI struct {
	logger    *slog.Logger
	verifier  PaystackWebhookVerifier
	processor PaystackWebhookProcessor
	telemetry BillingWebhookTelemetry
}

func NewBillingAPI(
	logger *slog.Logger,
	verifier PaystackWebhookVerifier,
	processor PaystackWebhookProcessor,
	telemetry BillingWebhookTelemetry,
) (*BillingAPI, error) {
	if logger == nil || verifier == nil || processor == nil {
		return nil, errors.New("Billing webhook API requires logger, verifier, and processor")
	}
	return &BillingAPI{logger: logger, verifier: verifier, processor: processor, telemetry: telemetry}, nil
}

func (api *BillingAPI) Register(mux *http.ServeMux) error {
	if api == nil || mux == nil {
		return errors.New("invalid Billing webhook API")
	}
	mux.HandleFunc("POST "+paystackWebhookPath, api.paystackWebhook)
	mux.HandleFunc(paystackWebhookPath, methodNotAllowed(http.MethodPost))
	return nil
}

func (api *BillingAPI) paystackWebhook(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, paystack.MaximumWebhookBodyBytes))
	if err != nil {
		api.observe(r.Context(), "rejected", "payload_too_large")
		WriteError(w, http.StatusRequestEntityTooLarge, APIError{Code: "WEBHOOK_TOO_LARGE", Message: "Webhook payload is too large."})
		return
	}
	event, err := api.verifier.Verify(r.Header.Get("X-Paystack-Signature"), body)
	clear(body)
	if err != nil {
		if errors.Is(err, billing.ErrWebhookInvalidSignature) {
			api.observe(r.Context(), "rejected", "invalid_signature")
			WriteError(w, http.StatusUnauthorized, APIError{Code: "INVALID_WEBHOOK_SIGNATURE", Message: "Webhook signature is invalid."})
			return
		}
		api.observe(r.Context(), "rejected", "invalid_payload")
		WriteError(w, http.StatusBadRequest, APIError{Code: "INVALID_WEBHOOK_PAYLOAD", Message: "Webhook payload is invalid."})
		return
	}
	result, err := api.processor.Process(r.Context(), event)
	if err != nil {
		switch {
		case errors.Is(err, billing.ErrWebhookTransactionNotFound):
			api.writeRetryable(w, r, "transaction_not_found", err)
		case errors.Is(err, billing.ErrWebhookTransactionConflict):
			api.observe(r.Context(), "rejected", "transaction_conflict")
			api.logger.Error("Paystack webhook conflicts with Billing state", append(requestLogAttributes(r), "event_type", event.Type, "reason", "transaction_conflict")...)
			WriteError(w, http.StatusUnprocessableEntity, APIError{Code: "WEBHOOK_TRANSACTION_CONFLICT", Message: "Webhook does not match the expected transaction."})
		default:
			api.writeRetryable(w, r, "repository_unavailable", err)
		}
		return
	}
	api.observe(r.Context(), "accepted", result.Outcome)
	api.logger.Info("Paystack webhook accepted", append(requestLogAttributes(r),
		"event_type", event.Type, "outcome", result.Outcome,
		"payment_id", result.PaymentID, "transaction_id", result.TransactionID)...)
	WriteSuccess(w, http.StatusOK, map[string]string{"status": "accepted"})
}

func (api *BillingAPI) writeRetryable(w http.ResponseWriter, r *http.Request, reason string, err error) {
	api.observe(r.Context(), "retry", reason)
	api.logger.Error("Paystack webhook processing deferred", append(requestLogAttributes(r), "reason", reason, "error", fmt.Errorf("%w", err))...)
	WriteError(w, http.StatusServiceUnavailable, APIError{Code: "WEBHOOK_PROCESSING_UNAVAILABLE", Message: "Webhook processing is temporarily unavailable."})
}

func (api *BillingAPI) observe(ctx context.Context, outcome string, reason string) {
	if api.telemetry != nil {
		api.telemetry.RecordBillingWebhook(ctx, outcome, reason)
	}
}
