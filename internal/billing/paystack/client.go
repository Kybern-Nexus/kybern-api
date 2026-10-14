// Package paystack adapts Paystack's HTTP API to Billing's provider port.
package paystack

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/mail"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/google/uuid"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
)

const (
	defaultBaseURL      = "https://api.paystack.co"
	defaultHTTPTimeout  = 10 * time.Second
	maximumResponseSize = 1 << 20
)

var (
	referencePattern = regexp.MustCompile(`^[A-Za-z0-9.=-]+$`)
	codePattern      = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
)

type Config struct {
	BaseURL     string
	CallbackURL string
	Timeout     time.Duration
	Channels    []string
}

func LoadConfigFromEnvironment() (string, Config, error) {
	timeout := defaultHTTPTimeout
	if value := os.Getenv("PAYSTACK_HTTP_TIMEOUT"); value != "" {
		parsed, err := time.ParseDuration(value)
		if err != nil || parsed <= 0 {
			return "", Config{}, errors.New("PAYSTACK_HTTP_TIMEOUT must be a positive duration")
		}
		timeout = parsed
	}
	channels := []string(nil)
	if value := os.Getenv("PAYSTACK_CHANNELS"); value != "" {
		for _, channel := range strings.Split(value, ",") {
			channel = strings.TrimSpace(channel)
			if channel == "" {
				return "", Config{}, errors.New("PAYSTACK_CHANNELS must not contain an empty entry")
			}
			channels = append(channels, channel)
		}
	}
	return os.Getenv("PAYSTACK_SECRET_KEY"), Config{
		BaseURL: os.Getenv("PAYSTACK_BASE_URL"), CallbackURL: os.Getenv("PAYSTACK_CALLBACK_URL"),
		Timeout: timeout, Channels: channels,
	}, nil
}

type Client struct {
	secretKey   string
	baseURL     *url.URL
	callbackURL string
	channels    []string
	httpClient  *http.Client
}

func NewClient(secretKey string, config Config, baseClient *http.Client) (*Client, error) {
	if err := validateSecretKey(secretKey); err != nil {
		return nil, err
	}
	baseURL := strings.TrimSpace(config.BaseURL)
	if baseURL == "" {
		baseURL = defaultBaseURL
	}
	parsedBaseURL, err := parseEndpointURL("PAYSTACK_BASE_URL", baseURL, true)
	if err != nil {
		return nil, err
	}
	if parsedBaseURL.Scheme == "https" && !strings.EqualFold(parsedBaseURL.Hostname(), "api.paystack.co") {
		return nil, errors.New("PAYSTACK_BASE_URL must use api.paystack.co outside loopback tests")
	}
	callbackURL := strings.TrimSpace(config.CallbackURL)
	if callbackURL != "" {
		if _, err := parseEndpointURL("PAYSTACK_CALLBACK_URL", callbackURL, false); err != nil {
			return nil, err
		}
	}
	channels, err := validateChannels(config.Channels)
	if err != nil {
		return nil, err
	}
	timeout := config.Timeout
	if timeout == 0 {
		timeout = defaultHTTPTimeout
	}
	if timeout < time.Second || timeout > 30*time.Second {
		return nil, errors.New("Paystack HTTP timeout must be between 1s and 30s")
	}
	if baseClient == nil {
		baseClient = &http.Client{}
	}
	httpClient := *baseClient
	transport := httpClient.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	httpClient.Transport = otelhttp.NewTransport(transport)
	httpClient.Timeout = timeout
	httpClient.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &Client{
		secretKey: secretKey, baseURL: parsedBaseURL, callbackURL: callbackURL,
		channels: channels, httpClient: &httpClient,
	}, nil
}

func (client *Client) Initialize(
	ctx context.Context,
	request billing.ProviderInitializationRequest,
) (billing.ProviderInitialization, error) {
	if client == nil || client.httpClient == nil || client.baseURL == nil || client.secretKey == "" {
		return billing.ProviderInitialization{}, billing.ErrPaymentProviderUnavailable
	}
	if err := validateInitializationRequest(request); err != nil {
		return billing.ProviderInitialization{}, err
	}
	metadata, err := json.Marshal(map[string]string{
		"kybern_payment_id": string(request.PaymentID),
		"kybern_purpose":    request.Purpose.String(),
		"kybern_subject_id": string(request.SubjectID),
	})
	if err != nil {
		return billing.ProviderInitialization{}, billing.ErrPaymentProviderProtocol
	}
	callbackURL := client.callbackURL
	if callbackURL != "" && request.Purpose == billing.PaymentPurposeAcademyEnrollment {
		callback, err := url.Parse(callbackURL)
		if err != nil {
			return billing.ProviderInitialization{}, billing.ErrPaymentProviderProtocol
		}
		query := callback.Query()
		query.Set("applicationId", string(request.SubjectID))
		callback.RawQuery = query.Encode()
		callbackURL = callback.String()
	}

	payload := initializeRequest{
		Email: request.CustomerEmail, Amount: strconv.FormatInt(request.Amount.MinorUnits, 10),
		Currency: request.Amount.Currency.String(), Reference: request.Reference,
		CallbackURL: callbackURL, Channels: client.channels, Metadata: string(metadata),
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return billing.ProviderInitialization{}, billing.ErrPaymentProviderProtocol
	}
	endpoint := client.baseURL.ResolveReference(&url.URL{Path: "/transaction/initialize"})
	httpRequest, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(encoded))
	if err != nil {
		return billing.ProviderInitialization{}, billing.ErrPaymentProviderProtocol
	}
	httpRequest.Header.Set("Authorization", "Bearer "+client.secretKey)
	httpRequest.Header.Set("Content-Type", "application/json")
	httpRequest.Header.Set("Accept", "application/json")
	httpRequest.Header.Set("User-Agent", "kybern-api/billing")

	response, err := client.httpClient.Do(httpRequest)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return billing.ProviderInitialization{}, ctxErr
		}
		return billing.ProviderInitialization{}, billing.ErrPaymentProviderUnavailable
	}
	defer response.Body.Close()
	body, err := readBoundedBody(response.Body)
	if err != nil {
		return billing.ProviderInitialization{}, err
	}
	var decoded initializeResponse
	if err := json.Unmarshal(body, &decoded); err != nil {
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			return billing.ProviderInitialization{}, mapProviderError(response.StatusCode, "unknown", "unknown")
		}
		return billing.ProviderInitialization{}, billing.ErrPaymentProviderProtocol
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 || !decoded.Status {
		return billing.ProviderInitialization{}, mapProviderError(response.StatusCode, decoded.Type, decoded.Code)
	}
	if decoded.Data.Reference != request.Reference || decoded.Data.AccessCode == "" ||
		!validAuthorizationURL(decoded.Data.AuthorizationURL) {
		return billing.ProviderInitialization{}, billing.ErrPaymentProviderProtocol
	}
	return billing.ProviderInitialization{
		AuthorizationURL: decoded.Data.AuthorizationURL,
		AccessCode:       decoded.Data.AccessCode,
		Reference:        decoded.Data.Reference,
	}, nil
}

type initializeRequest struct {
	Email       string   `json:"email"`
	Amount      string   `json:"amount"`
	Currency    string   `json:"currency"`
	Reference   string   `json:"reference"`
	CallbackURL string   `json:"callback_url,omitempty"`
	Channels    []string `json:"channels,omitempty"`
	Metadata    string   `json:"metadata"`
}

type initializeResponse struct {
	Status bool   `json:"status"`
	Type   string `json:"type"`
	Code   string `json:"code"`
	Data   struct {
		AuthorizationURL string `json:"authorization_url"`
		AccessCode       string `json:"access_code"`
		Reference        string `json:"reference"`
	} `json:"data"`
}

func validateSecretKey(secretKey string) error {
	if secretKey != strings.TrimSpace(secretKey) ||
		(!strings.HasPrefix(secretKey, "sk_test_") && !strings.HasPrefix(secretKey, "sk_live_")) ||
		len(secretKey) < 12 || len(secretKey) > 256 || strings.ContainsAny(secretKey, "\r\n\t ") {
		return errors.New("PAYSTACK_SECRET_KEY must be a valid backend secret key")
	}
	return nil
}

func parseEndpointURL(name string, value string, allowPathlessOnly bool) (*url.URL, error) {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.Fragment != "" {
		return nil, fmt.Errorf("%s must be an absolute URL without credentials or fragment", name)
	}
	if parsed.Scheme != "https" && !(parsed.Scheme == "http" && isLoopbackHost(parsed.Hostname())) {
		return nil, fmt.Errorf("%s must use HTTPS except for loopback tests", name)
	}
	if allowPathlessOnly && parsed.Path != "" && parsed.Path != "/" {
		return nil, fmt.Errorf("%s must not contain a path", name)
	}
	return parsed, nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func validateChannels(channels []string) ([]string, error) {
	allowed := map[string]bool{
		"card": true, "bank": true, "apple_pay": true, "ussd": true,
		"qr": true, "mobile_money": true, "bank_transfer": true,
		"eft": true, "capitec_pay": true, "payattitude": true,
	}
	result := make([]string, 0, len(channels))
	seen := make(map[string]bool, len(channels))
	for _, channel := range channels {
		if channel != strings.TrimSpace(channel) || !allowed[channel] || seen[channel] {
			return nil, errors.New("Paystack channels must be unique supported channel codes")
		}
		seen[channel] = true
		result = append(result, channel)
	}
	return result, nil
}

func validateInitializationRequest(request billing.ProviderInitializationRequest) error {
	address, err := mail.ParseAddress(request.CustomerEmail)
	if err != nil || address.Address != request.CustomerEmail || len(request.CustomerEmail) > 254 {
		return errors.New("Paystack customer email must be a valid bare address")
	}
	if request.Amount.Currency != billing.CurrencyNGN || request.Amount.MinorUnits <= 0 {
		return errors.New("Paystack amount must be positive NGN minor units")
	}
	if len(request.Reference) < 1 || len(request.Reference) > 128 || !referencePattern.MatchString(request.Reference) {
		return errors.New("Paystack reference contains unsupported characters")
	}
	if _, err := uuid.Parse(string(request.PaymentID)); err != nil {
		return errors.New("Paystack payment ID must be a UUID")
	}
	if _, err := uuid.Parse(string(request.SubjectID)); err != nil {
		return errors.New("Paystack subject ID must be a UUID")
	}
	if request.Purpose != billing.PaymentPurposeAcademyEnrollment {
		return errors.New("Paystack initialization metadata is incomplete")
	}
	return nil
}

func readBoundedBody(reader io.Reader) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(reader, maximumResponseSize+1))
	if err != nil {
		return nil, billing.ErrPaymentProviderUnavailable
	}
	if len(body) > maximumResponseSize {
		return nil, billing.ErrPaymentProviderProtocol
	}
	return body, nil
}

func validAuthorizationURL(value string) bool {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || parsed.Fragment != "" {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	return host == "paystack.com" || strings.HasSuffix(host, ".paystack.com")
}

func mapProviderError(statusCode int, errorType string, code string) error {
	errorType = safeCode(errorType)
	code = safeCode(code)
	kind := billing.ErrPaymentProviderRejected
	if statusCode == http.StatusRequestTimeout || statusCode == http.StatusUnauthorized ||
		statusCode == http.StatusTooManyRequests || statusCode >= 500 {
		kind = billing.ErrPaymentProviderUnavailable
	}
	return providerError{kind: kind, statusCode: statusCode, errorType: errorType, code: code}
}

func safeCode(value string) string {
	if !codePattern.MatchString(value) {
		return "unknown"
	}
	return value
}

type providerError struct {
	kind       error
	statusCode int
	errorType  string
	code       string
}

func (err providerError) Error() string {
	return fmt.Sprintf("%s (HTTP %d, type %s, code %s)", err.kind, err.statusCode, err.errorType, err.code)
}

func (err providerError) Unwrap() error { return err.kind }
