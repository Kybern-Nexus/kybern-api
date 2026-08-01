package paystack

import (
	"crypto/hmac"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/billing"
)

func TestWebhookVerifierAuthenticatesExactRawBody(t *testing.T) {
	verifier, err := NewWebhookVerifier(testSecretKey)
	if err != nil {
		t.Fatalf("NewWebhookVerifier() error = %v", err)
	}
	verifier.clock = func() time.Time { return time.Date(2026, 8, 1, 18, 0, 0, 0, time.UTC) }
	body := []byte(`{"event":"charge.success","data":{"id":4099260516,"status":"success","reference":"KYN-REFERENCE-001","amount":25000000,"currency":"NGN","paid_at":"2026-08-01T17:59:00Z","channel":"card","fees":375000,"customer":{"email":"must-not-be-retained@example.com"}}}`)
	event, err := verifier.Verify(testWebhookSignature(testSecretKey, body), body)
	if err != nil {
		t.Fatalf("Verify() error = %v", err)
	}
	if event.ProviderTransactionID != "4099260516" || event.Reference != "KYN-REFERENCE-001" ||
		event.Amount.MinorUnits != 25_000_000 || event.Fee.MinorUnits != 375_000 || event.Channel != "card" {
		t.Fatalf("event = %+v", event)
	}

	tampered := append([]byte(nil), body...)
	tampered[len(tampered)-2] = 'X'
	if _, err := verifier.Verify(testWebhookSignature(testSecretKey, body), tampered); !errors.Is(err, billing.ErrWebhookInvalidSignature) {
		t.Fatalf("tampered Verify() error = %v", err)
	}
}

func TestWebhookVerifierRejectsInvalidFinancialPayload(t *testing.T) {
	verifier, err := NewWebhookVerifier(testSecretKey)
	if err != nil {
		t.Fatalf("NewWebhookVerifier() error = %v", err)
	}
	body := []byte(`{"event":"charge.success","data":{"id":1,"status":"success","reference":"ref","amount":100,"currency":"USD","paid_at":"2026-08-01T17:59:00Z","channel":"card","fees":0}}`)
	if _, err := verifier.Verify(testWebhookSignature(testSecretKey, body), body); !errors.Is(err, billing.ErrWebhookInvalidPayload) {
		t.Fatalf("Verify() error = %v", err)
	}
}

func TestWebhookVerifierAcceptsUnsupportedSignedEventWithoutParsingPII(t *testing.T) {
	verifier, err := NewWebhookVerifier(testSecretKey)
	if err != nil {
		t.Fatalf("NewWebhookVerifier() error = %v", err)
	}
	body := []byte(`{"event":"customeridentification.success","data":{"customer_email":"private@example.com"}}`)
	event, err := verifier.Verify(testWebhookSignature(testSecretKey, body), body)
	if err != nil || event.Supported() || event.Type != "customeridentification.success" {
		t.Fatalf("Verify() event/error = %+v/%v", event, err)
	}
}

func testWebhookSignature(secret string, body []byte) string {
	mac := hmac.New(sha512.New, []byte(secret))
	_, _ = mac.Write(body)
	return hex.EncodeToString(mac.Sum(nil))
}
