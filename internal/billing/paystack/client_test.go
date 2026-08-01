package paystack

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/billing"
)

const testSecretKey = "sk_test_not-a-real-secret"

func TestClientInitializesTransactionWithBackendOnlyContract(t *testing.T) {
	var received initializeRequest
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.Method != http.MethodPost || request.URL.Path != "/transaction/initialize" {
			t.Errorf("request = %s %s", request.Method, request.URL.Path)
		}
		if request.Header.Get("Authorization") != "Bearer "+testSecretKey ||
			request.Header.Get("Content-Type") != "application/json" {
			t.Errorf("request headers = %v", request.Header)
		}
		if err := json.NewDecoder(request.Body).Decode(&received); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{
			"status":true,
			"message":"Authorization URL created",
			"data":{
				"authorization_url":"https://checkout.paystack.com/access_001",
				"access_code":"access_001",
				"reference":"KYN-REFERENCE-001"
			}
		}`))
	}))
	defer server.Close()
	client, err := NewClient(testSecretKey, Config{
		BaseURL: server.URL, CallbackURL: "http://localhost:3000/payments/callback",
		Timeout: 2 * time.Second, Channels: []string{"card", "bank_transfer"},
	}, server.Client())
	if err != nil {
		t.Fatalf("NewClient() error = %v", err)
	}
	result, err := client.Initialize(context.Background(), testInitializationRequest())
	if err != nil {
		t.Fatalf("Initialize() error = %v", err)
	}
	if result.AccessCode != "access_001" || result.Reference != "KYN-REFERENCE-001" {
		t.Fatalf("result = %+v", result)
	}
	if received.Email != "applicant@example.com" || received.Amount != "25000000" ||
		received.Currency != "NGN" || received.CallbackURL == "" || len(received.Channels) != 2 {
		t.Fatalf("Paystack request = %+v", received)
	}
	if strings.Contains(received.Metadata, "applicant@example.com") ||
		!strings.Contains(received.Metadata, "kybern_payment_id") ||
		!strings.Contains(received.Metadata, "academy_enrollment") {
		t.Fatalf("safe metadata = %q", received.Metadata)
	}
}

func TestClientReturnsSanitizedProviderError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusBadRequest)
		_, _ = writer.Write([]byte(`{
			"status":false,
			"message":"applicant@example.com and sk_test_leaked must be fixed",
			"type":"validation_error",
			"code":"invalid_amount"
		}`))
	}))
	defer server.Close()
	client, err := NewClient(testSecretKey, Config{BaseURL: server.URL}, server.Client())
	if err != nil {
		t.Fatalf("NewClient() error = %v", err)
	}
	_, err = client.Initialize(context.Background(), testInitializationRequest())
	if !errors.Is(err, billing.ErrPaymentProviderRejected) ||
		strings.Contains(err.Error(), "applicant@example.com") || strings.Contains(err.Error(), "sk_test_leaked") {
		t.Fatalf("Initialize() error = %v", err)
	}
}

func TestClientRejectsMismatchedReferenceAndRedirects(t *testing.T) {
	t.Run("mismatched reference", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
			_, _ = writer.Write([]byte(`{
				"status":true,
				"data":{
					"authorization_url":"https://checkout.paystack.com/access_001",
					"access_code":"access_001",
					"reference":"WRONG-REFERENCE"
				}
			}`))
		}))
		defer server.Close()
		client, err := NewClient(testSecretKey, Config{BaseURL: server.URL}, server.Client())
		if err != nil {
			t.Fatalf("NewClient() error = %v", err)
		}
		_, err = client.Initialize(context.Background(), testInitializationRequest())
		if !errors.Is(err, billing.ErrPaymentProviderProtocol) {
			t.Fatalf("Initialize() error = %v", err)
		}
	})

	t.Run("redirect", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
			http.Redirect(writer, &http.Request{}, "https://evil.example/collect", http.StatusTemporaryRedirect)
		}))
		defer server.Close()
		client, err := NewClient(testSecretKey, Config{BaseURL: server.URL}, server.Client())
		if err != nil {
			t.Fatalf("NewClient() error = %v", err)
		}
		_, err = client.Initialize(context.Background(), testInitializationRequest())
		if !errors.Is(err, billing.ErrPaymentProviderRejected) {
			t.Fatalf("Initialize() error = %v", err)
		}
	})
}

func TestClientRejectsUnsafeConfiguration(t *testing.T) {
	for _, test := range []struct {
		name   string
		secret string
		config Config
	}{
		{name: "public key", secret: "pk_test_public", config: Config{}},
		{name: "remote HTTP", secret: testSecretKey, config: Config{BaseURL: "http://api.example.com"}},
		{name: "non-Paystack HTTPS", secret: testSecretKey, config: Config{BaseURL: "https://api.example.com"}},
		{name: "credentials in callback", secret: testSecretKey, config: Config{CallbackURL: "https://user:pass@example.com/callback"}},
		{name: "duplicate channel", secret: testSecretKey, config: Config{Channels: []string{"card", "card"}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := NewClient(test.secret, test.config, nil); err == nil {
				t.Fatal("NewClient() error = nil")
			}
		})
	}
}

func testInitializationRequest() billing.ProviderInitializationRequest {
	return billing.ProviderInitializationRequest{
		CustomerEmail: "applicant@example.com",
		Amount:        billing.Money{MinorUnits: 25_000_000, Currency: billing.CurrencyNGN},
		Reference:     "KYN-REFERENCE-001",
		PaymentID:     "41000000-0000-4000-8000-000000000001",
		Purpose:       billing.PaymentPurposeAcademyEnrollment,
		SubjectID:     "44000000-0000-4000-8000-000000000004",
	}
}
