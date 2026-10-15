package paystack

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// VerifyCharge only accepts a server-owned reference. HTTPS provider verification
// enters the same immutable receipt/allocation flow as a signed webhook.
func (c *Client) VerifyCharge(ctx context.Context, reference string) (string, *billing.PaystackWebhookEvent, error) {
	if c == nil || c.httpClient == nil || c.baseURL == nil || c.secretKey == "" {
		return "", nil, billing.ErrPaymentProviderUnavailable
	}
	if !referencePattern.MatchString(reference) || len(reference) > 128 {
		return "", nil, billing.ErrPaymentProviderProtocol
	}
	endpoint := c.baseURL.ResolveReference(&url.URL{Path: "/transaction/verify/" + reference})
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return "", nil, billing.ErrPaymentProviderUnavailable
	}
	request.Header.Set("Authorization", "Bearer "+c.secretKey)
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", "kybern-api/billing")
	response, err := c.httpClient.Do(request)
	if err != nil {
		return "", nil, billing.ErrPaymentProviderUnavailable
	}
	defer response.Body.Close()
	body, err := readBoundedBody(response.Body)
	if err != nil {
		return "", nil, err
	}
	if response.StatusCode != http.StatusOK {
		return "", nil, billing.ErrPaymentProviderUnavailable
	}
	var envelope struct {
		Status bool `json:"status"`
		Data   struct {
			ID        json.Number `json:"id"`
			Reference string      `json:"reference"`
			Status    string      `json:"status"`
			Amount    int64       `json:"amount"`
			Currency  string      `json:"currency"`
			PaidAt    time.Time   `json:"paid_at"`
			Fees      int64       `json:"fees"`
			Channel   string      `json:"channel"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil || !envelope.Status || envelope.Data.Reference != reference {
		return "", nil, billing.ErrPaymentProviderProtocol
	}
	data := envelope.Data
	if data.Status != "success" {
		if data.Status == "failed" || data.Status == "abandoned" || data.Status == "reversed" {
			return "not_confirmed", nil, nil
		}
		return "payment_processing", nil, nil
	}
	id, err := strconv.ParseUint(data.ID.String(), 10, 64)
	if err != nil || id == 0 || data.Currency != "NGN" {
		return "", nil, billing.ErrPaymentProviderProtocol
	}
	event := billing.PaystackWebhookEvent{Type: billing.PaystackChargeSuccessEvent, ProviderTransactionID: strconv.FormatUint(id, 10), Reference: reference, Status: "success", Amount: billing.Money{MinorUnits: data.Amount, Currency: billing.CurrencyNGN}, Fee: billing.Money{MinorUnits: data.Fees, Currency: billing.CurrencyNGN}, Channel: data.Channel, PaidAt: data.PaidAt, ReceivedAt: time.Now().UTC(), PayloadSHA256: sha256.Sum256(body)}
	if err := event.Validate(); err != nil {
		return "", nil, billing.ErrPaymentProviderProtocol
	}
	return "payment_received", &event, nil
}
