package paystack

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/billing"
)

const MaximumWebhookBodyBytes = 256 * 1024

type WebhookVerifier struct {
	secret []byte
	clock  func() time.Time
}

func NewWebhookVerifier(secretKey string) (*WebhookVerifier, error) {
	if err := validateSecretKey(secretKey); err != nil {
		return nil, err
	}
	return &WebhookVerifier{secret: []byte(secretKey), clock: time.Now}, nil
}

func (verifier *WebhookVerifier) Verify(signature string, body []byte) (billing.PaystackWebhookEvent, error) {
	if verifier == nil || len(verifier.secret) == 0 || verifier.clock == nil {
		return billing.PaystackWebhookEvent{}, billing.ErrWebhookUnavailable
	}
	if len(body) == 0 || len(body) > MaximumWebhookBodyBytes {
		return billing.PaystackWebhookEvent{}, billing.ErrWebhookInvalidPayload
	}
	provided, err := hex.DecodeString(strings.TrimSpace(signature))
	if err != nil || len(provided) != sha512.Size {
		return billing.PaystackWebhookEvent{}, billing.ErrWebhookInvalidSignature
	}
	mac := hmac.New(sha512.New, verifier.secret)
	_, _ = mac.Write(body)
	if !hmac.Equal(provided, mac.Sum(nil)) {
		return billing.PaystackWebhookEvent{}, billing.ErrWebhookInvalidSignature
	}

	var envelope struct {
		Event string          `json:"event"`
		Data  json.RawMessage `json:"data"`
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	if err := decoder.Decode(&envelope); err != nil || strings.TrimSpace(envelope.Event) == "" ||
		decoder.Decode(&struct{}{}) != io.EOF {
		return billing.PaystackWebhookEvent{}, billing.ErrWebhookInvalidPayload
	}
	digest := sha256.Sum256(body)
	receivedAt := verifier.clock().UTC()
	if envelope.Event != billing.PaystackChargeSuccessEvent {
		event := billing.PaystackWebhookEvent{Type: envelope.Event, PayloadSHA256: digest, ReceivedAt: receivedAt}
		if err := event.Validate(); err != nil {
			return billing.PaystackWebhookEvent{}, err
		}
		return event, nil
	}

	var data struct {
		ID        json.Number `json:"id"`
		Status    string      `json:"status"`
		Reference string      `json:"reference"`
		Amount    int64       `json:"amount"`
		Currency  string      `json:"currency"`
		PaidAt    time.Time   `json:"paid_at"`
		Channel   string      `json:"channel"`
		Fees      *int64      `json:"fees"`
	}
	dataDecoder := json.NewDecoder(bytes.NewReader(envelope.Data))
	dataDecoder.UseNumber()
	if err := dataDecoder.Decode(&data); err != nil || dataDecoder.Decode(&struct{}{}) != io.EOF {
		return billing.PaystackWebhookEvent{}, billing.ErrWebhookInvalidPayload
	}
	providerID, err := strconv.ParseUint(data.ID.String(), 10, 64)
	if err != nil || providerID == 0 || data.Currency != billing.CurrencyNGN.String() {
		return billing.PaystackWebhookEvent{}, billing.ErrWebhookInvalidPayload
	}
	fee := int64(0)
	if data.Fees != nil {
		fee = *data.Fees
	}
	event := billing.PaystackWebhookEvent{
		Type: billing.PaystackChargeSuccessEvent, ProviderTransactionID: strconv.FormatUint(providerID, 10),
		Reference: data.Reference, Status: data.Status,
		Amount:  billing.Money{MinorUnits: data.Amount, Currency: billing.CurrencyNGN},
		Fee:     billing.Money{MinorUnits: fee, Currency: billing.CurrencyNGN},
		Channel: data.Channel, PaidAt: data.PaidAt.UTC(), PayloadSHA256: digest, ReceivedAt: receivedAt,
	}
	if err := event.Validate(); err != nil {
		return billing.PaystackWebhookEvent{}, errors.Join(billing.ErrWebhookInvalidPayload, err)
	}
	return event, nil
}
