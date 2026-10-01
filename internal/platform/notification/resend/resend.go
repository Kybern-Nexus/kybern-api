// Package resend implements the Platform notification port for approved
// Identity action emails. It never persists secrets or exposes provider bodies.
package resend

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/mail"
	"net/url"
	"strings"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/notification"
	"github.com/google/uuid"
)

var ErrConfiguration = errors.New("invalid Resend Identity email configuration")

type Config struct {
	APIKey, From, ActionBaseURL string
	AllowLocalHTTP              bool
}

func (Config) Format(s fmt.State, _ rune)   { _, _ = io.WriteString(s, "[REDACTED email configuration]") }
func (Config) MarshalJSON() ([]byte, error) { return nil, notification.ErrSensitiveValue }

// Load requires explicit opt-in. Credentials can be staged safely while UI
// routes are not built; incomplete enabled configuration fails closed.
func Load(getenv func(string) string) (Config, bool, error) {
	enabled := getenv("IDENTITY_EMAIL_ENABLED")
	if enabled == "" || enabled == "false" {
		return Config{}, false, nil
	}
	if enabled != "true" {
		return Config{}, false, ErrConfiguration
	}
	c := Config{APIKey: getenv("RESEND_API_KEY"), From: getenv("IDENTITY_EMAIL_FROM"), ActionBaseURL: getenv("IDENTITY_EMAIL_ACTION_BASE_URL"), AllowLocalHTTP: getenv("APP_ENV") == "development" || getenv("APP_ENV") == "test" || getenv("APP_ENV") == ""}
	if c.validate() != nil {
		return Config{}, false, ErrConfiguration
	}
	return c, true, nil
}
func (c Config) validate() error {
	if !strings.HasPrefix(c.APIKey, "re_") || len(c.APIKey) <= 3 || len(c.APIKey) > 512 {
		return ErrConfiguration
	}
	for _, r := range c.APIKey {
		if r <= 32 || r > 126 {
			return ErrConfiguration
		}
	}
	if len(c.From) > 320 || strings.ContainsAny(c.From, "\r\n") {
		return ErrConfiguration
	}
	if _, err := mail.ParseAddress(c.From); err != nil {
		return ErrConfiguration
	}
	u, err := url.Parse(c.ActionBaseURL)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || len(c.ActionBaseURL) > 2048 {
		return ErrConfiguration
	}
	local := u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"
	if u.Scheme != "https" && !(c.AllowLocalHTTP && local && u.Scheme == "http") {
		return ErrConfiguration
	}
	return nil
}

type Sender struct {
	config   Config
	client   *http.Client
	endpoint string
	slots    chan struct{}
}

func (*Sender) Format(s fmt.State, _ rune) { _, _ = io.WriteString(s, "[REDACTED email sender]") }

func New(c Config, client *http.Client) (*Sender, error) {
	if c.validate() != nil {
		return nil, ErrConfiguration
	}
	if client == nil {
		client = &http.Client{}
	}
	clone := *client
	clone.Timeout = 10 * time.Second
	clone.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &Sender{config: c, client: &clone, endpoint: "https://api.resend.com/emails", slots: make(chan struct{}, 4)}, nil
}
func (s *Sender) Ready(ctx context.Context) error {
	if s == nil || s.client == nil {
		return notification.ErrDeliveryUnavailable
	}
	if ctx.Err() != nil {
		return notification.ErrDeliveryUnavailable
	}
	return nil
}

func (s *Sender) Send(ctx context.Context, m notification.Message) error {
	if s.Ready(ctx) != nil {
		return notification.ErrDeliveryUnavailable
	}
	if m.Validate() != nil || m.Action == nil || !m.Action.ExpiresAt.After(time.Now()) {
		return notification.ErrInvalidMessage
	}
	subject, path := "", ""
	switch m.Template {
	case "identity.email_verification.v1":
		subject, path = "Verify your Kybern email", "/verify-email"
	case "identity.password_reset.v1":
		subject, path = "Reset your Kybern password", "/reset-password"
	case "identity.password_setup.v1":
		subject, path = "Set up your Kybern password", "/set-password"
	case "identity.invitation.v1":
		subject, path = "Your Kybern invitation", "/accept-invitation"
	case "academy.applicant_access.v1":
		subject, path = "Continue your Kybern Academy application", "/apply/confirm"
	default:
		return notification.ErrInvalidMessage
	}
	if m.Action.Kind != m.Template {
		return notification.ErrInvalidMessage
	}
	u, _ := url.Parse(s.config.ActionBaseURL)
	u.Path = strings.TrimRight(u.Path, "/") + path
	u.RawPath = ""
	// Fragments do not reach frontend servers or referrer headers. The frontend
	// must remove the fragment and POST the token to the matching Identity route.
	u.Fragment = "token=" + url.QueryEscape(m.Action.Secret.Encoded())
	link := u.String()
	expiry := m.Action.ExpiresAt.UTC().Format(time.RFC3339)
	plain := subject + "\n\nOpen this link to continue:\n" + link + "\n\nThis one-time link expires at " + expiry + ". If you did not request this, ignore this email."
	markup := "<p>" + html.EscapeString(subject) + "</p><p><a href=\"" + html.EscapeString(link) + "\">Continue securely</a></p><p>This one-time link expires at " + html.EscapeString(expiry) + ". If you did not request this, ignore this email.</p>"
	payload := struct {
		From    string   `json:"from"`
		To      []string `json:"to"`
		Subject string   `json:"subject"`
		Text    string   `json:"text"`
		HTML    string   `json:"html"`
	}{s.config.From, []string{m.Recipient}, subject, plain, markup}
	raw, err := json.Marshal(payload)
	if err != nil {
		return notification.ErrInvalidMessage
	}
	// net/http may still own/read the request body after Do returns (for example
	// an early server rejection). Do not mutate its backing buffer on return.
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		return notification.ErrDeliveryUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.endpoint, bytes.NewReader(raw))
	if err != nil {
		return notification.ErrDeliveryUnavailable
	}
	// Disable net/http replay on reused-connection failures as well as explicit
	// retry loops. A request-scoped one-time action has no background retry job.
	req.GetBody = nil
	req.Header.Set("Authorization", "Bearer "+s.config.APIKey)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "kybern-api/identity-email")
	req.Header.Set("Idempotency-Key", m.IdempotencyKey)
	response, err := s.client.Do(req)
	if err != nil {
		return notification.ErrDeliveryUnavailable
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 4097))
	defer clear(body)
	if err != nil || len(body) > 4096 {
		return notification.ErrDeliveryUnavailable
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return notification.ErrDeliveryUnavailable
	}
	var receipt struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(body, &receipt) != nil {
		return notification.ErrDeliveryUnavailable
	}
	if id, err := uuid.Parse(receipt.ID); err != nil || id == uuid.Nil {
		return notification.ErrDeliveryUnavailable
	}
	return nil
}
