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
	if m.Validate() != nil {
		return notification.ErrInvalidMessage
	}
	if m.Action != nil && !m.Action.ExpiresAt.After(time.Now()) {
		return notification.ErrInvalidMessage
	}
	type emailContent struct {
		subject    string
		headline   string
		bodyText   string
		path       string
		buttonText string
		metadata   [][2]string
	}

	var content emailContent
	switch m.Template {
	case "identity.email_verification.v1":
		if m.Action == nil || m.Action.Kind != m.Template {
			return notification.ErrInvalidMessage
		}
		content = emailContent{
			subject:    "Verify your Kybern email",
			headline:   "Verify your email address",
			bodyText:   "Thank you for joining Kybern. Please verify your email address to complete your account setup and ensure your security credentials are protected.",
			path:       "/verify-email",
			buttonText: "Verify Email",
		}
	case "identity.password_reset.v1":
		if m.Action == nil || m.Action.Kind != m.Template {
			return notification.ErrInvalidMessage
		}
		content = emailContent{
			subject:    "Reset your Kybern password",
			headline:   "Reset your password",
			bodyText:   "We received a request to reset the password for your Kybern account. Click the button below to choose a new password.",
			path:       "/reset-password",
			buttonText: "Reset Password",
		}
	case "identity.password_setup.v1":
		if m.Action == nil || m.Action.Kind != m.Template {
			return notification.ErrInvalidMessage
		}
		content = emailContent{
			subject:    "Set up your Kybern password",
			headline:   "Set up your password",
			bodyText:   "Your Kybern account has been created. Click the button below to choose a secure password and activate your access.",
			path:       "/set-password",
			buttonText: "Set Up Password",
		}
	case "identity.invitation.v1":
		if m.Action == nil || m.Action.Kind != m.Template {
			return notification.ErrInvalidMessage
		}
		content = emailContent{
			subject:    "Your Kybern invitation",
			headline:   "You have been invited to Kybern",
			bodyText:   "You have been invited to join Kybern. Click the button below to accept your invitation and configure your account.",
			path:       "/accept-invitation",
			buttonText: "Accept Invitation",
		}
	case "academy.applicant_access.v1":
		if m.Action == nil || m.Action.Kind != m.Template {
			return notification.ErrInvalidMessage
		}
		content = emailContent{
			subject:    "Continue your Kybern Academy application",
			headline:   "Continue your application",
			bodyText:   "Welcome back. Use the secure link below to resume and complete your Kybern Academy admission application.",
			path:       "/apply/confirm",
			buttonText: "Continue Application",
		}
	case "academy.enrollment.confirmed.v1":
		courseName := m.Parameters["course_name"]
		cohortName := m.Parameters["cohort_name"]
		startsAt := m.Parameters["cohort_starts_at"]

		var meta [][2]string
		if courseName != "" {
			meta = append(meta, [2]string{"Course", courseName})
		}
		if cohortName != "" {
			meta = append(meta, [2]string{"Cohort", cohortName})
		}
		if startsAt != "" {
			if t, err := time.Parse(time.RFC3339, startsAt); err == nil {
				startsAt = t.Format("January 2, 2006")
			}
			meta = append(meta, [2]string{"Starts", startsAt})
		}

		if m.Action != nil {
			if m.Action.Kind != "identity.password_setup.v1" {
				return notification.ErrInvalidMessage
			}
			subject := "Welcome to Kybern Academy - Set up your password"
			if courseName != "" {
				subject = "Welcome to " + courseName + " - Set up your password"
			}
			content = emailContent{
				subject:    subject,
				headline:   "Your enrollment is confirmed!",
				bodyText:   "Welcome to Kybern Academy! Your payment has been received and your seat is confirmed. To access your learner workspace, coursework, and cohort materials, please set up your account password below.",
				path:       "/set-password",
				buttonText: "Set Up Your Password",
				metadata:   meta,
			}
		} else {
			subject := "Welcome to Kybern Academy"
			if courseName != "" {
				subject = "Enrollment confirmed: " + courseName
			}
			content = emailContent{
				subject:    subject,
				headline:   "Your enrollment is confirmed!",
				bodyText:   "Welcome back! Your payment has been received and your enrollment is confirmed. Log in to your learner workspace to view your upcoming schedule and materials.",
				path:       "/login",
				buttonText: "Go to Learner Dashboard",
				metadata:   meta,
			}
		}
	default:
		return notification.ErrInvalidMessage
	}

	u, _ := url.Parse(s.config.ActionBaseURL)
	u.Path = strings.TrimRight(u.Path, "/") + content.path
	u.RawPath = ""

	var plain strings.Builder
	plain.WriteString(content.subject)
	plain.WriteString("\n\n")
	plain.WriteString(content.bodyText)
	plain.WriteString("\n\n")
	if len(content.metadata) > 0 {
		for _, item := range content.metadata {
			plain.WriteString(item[0])
			plain.WriteString(": ")
			plain.WriteString(item[1])
			plain.WriteString("\n")
		}
		plain.WriteString("\n")
	}

	var link string
	var expiry string
	if m.Action != nil {
		u.Fragment = "token=" + url.QueryEscape(m.Action.Secret.Encoded())
		link = u.String()
		expiry = m.Action.ExpiresAt.UTC().Format(time.RFC3339)
		plain.WriteString("Open this link to continue:\n")
		plain.WriteString(link)
		plain.WriteString("\n\nThis one-time link expires at ")
		plain.WriteString(expiry)
		plain.WriteString(". If you did not request this, ignore this email.\n")
	} else {
		link = u.String()
		plain.WriteString("Open this link to continue:\n")
		plain.WriteString(link)
		plain.WriteString("\n")
	}
	plain.WriteString("\n— Kybern Academy")

	var metadataHTML strings.Builder
	if len(content.metadata) > 0 {
		metadataHTML.WriteString(`<table role="presentation" cellpadding="0" cellspacing="0" style="width:100%;margin-bottom:24px;border:1px solid #334155;border-radius:8px;background-color:#0f172a;border-spacing:0;overflow:hidden;">`)
		for _, item := range content.metadata {
			metadataHTML.WriteString(`<tr><td style="padding:10px 16px;color:#94a3b8;font-size:13px;font-weight:600;text-transform:uppercase;letter-spacing:0.04em;border-bottom:1px solid #1e293b;width:35%;">`)
			metadataHTML.WriteString(html.EscapeString(item[0]))
			metadataHTML.WriteString(`</td><td style="padding:10px 16px;color:#f8fafc;font-size:14px;font-weight:500;border-bottom:1px solid #1e293b;">`)
			metadataHTML.WriteString(html.EscapeString(item[1]))
			metadataHTML.WriteString(`</td></tr>`)
		}
		metadataHTML.WriteString(`</table>`)
	}

	var actionHTML strings.Builder
	actionHTML.WriteString(`<table role="presentation" cellpadding="0" cellspacing="0" style="margin:24px 0 28px 0;"><tr><td><a href="`)
	actionHTML.WriteString(html.EscapeString(link))
	actionHTML.WriteString(`" style="display:inline-block;background-color:#ca8a04;color:#0f172a;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,sans-serif;font-size:15px;font-weight:700;text-decoration:none;padding:12px 28px;border-radius:6px;text-align:center;box-shadow:0 1px 2px rgba(0,0,0,0.2);">`)
	actionHTML.WriteString(html.EscapeString(content.buttonText))
	actionHTML.WriteString(`</a></td></tr></table>`)

	var footerNoticeHTML string
	if m.Action != nil {
		footerNoticeHTML = `<p style="margin:0 0 12px 0;color:#94a3b8;font-size:13px;line-height:1.5;">This one-time link expires at <strong style="color:#cbd5e1;">` + html.EscapeString(expiry) + `</strong>. If you did not request this, you can safely ignore this email.</p>` +
			`<p style="margin:0;color:#64748b;font-size:12px;line-height:1.4;word-break:break-all;">Direct link fallback: <a href="` + html.EscapeString(link) + `" style="color:#38bdf8;text-decoration:none;">` + html.EscapeString(link) + `</a></p>`
	} else {
		footerNoticeHTML = `<p style="margin:0;color:#64748b;font-size:12px;line-height:1.4;word-break:break-all;">Direct link: <a href="` + html.EscapeString(link) + `" style="color:#38bdf8;text-decoration:none;">` + html.EscapeString(link) + `</a></p>`
	}

	markup := `<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1.0">
  <title>` + html.EscapeString(content.subject) + `</title>
</head>
<body style="margin:0;padding:0;background-color:#0f172a;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;-webkit-font-smoothing:antialiased;">
  <div style="background-color:#0f172a;padding:40px 16px;">
    <table role="presentation" cellpadding="0" cellspacing="0" style="max-width:560px;margin:0 auto;width:100%;">
      <tr>
        <td style="background-color:#1e293b;border:1px solid #334155;border-radius:10px;padding:32px 32px 28px 32px;color:#f8fafc;">
          <!-- Brand Badge -->
          <div style="margin-bottom:24px;">
            <span style="display:inline-block;background-color:#ca8a04;color:#0f172a;font-weight:800;font-size:12px;padding:4px 8px;border-radius:4px;letter-spacing:0.06em;text-transform:uppercase;">Kybern</span>
            <span style="color:#f8fafc;font-weight:700;font-size:15px;margin-left:8px;vertical-align:middle;">Academy</span>
          </div>
          <!-- Headline -->
          <h1 style="color:#f8fafc;font-size:22px;font-weight:700;line-height:1.3;margin:0 0 16px 0;">` + html.EscapeString(content.headline) + `</h1>
          <!-- Body text -->
          <p style="color:#cbd5e1;font-size:15px;line-height:1.6;margin:0 0 20px 0;">` + html.EscapeString(content.bodyText) + `</p>
          <!-- Metadata (if present) -->
          ` + metadataHTML.String() + `
          <!-- CTA Button -->
          ` + actionHTML.String() + `
          <!-- Divider -->
          <div style="height:1px;background-color:#334155;margin:24px 0 20px 0;"></div>
          <!-- Security / Expiry Notice -->
          ` + footerNoticeHTML + `
        </td>
      </tr>
      <tr>
        <td style="padding-top:20px;text-align:center;color:#64748b;font-size:12px;line-height:1.5;">
          Kybern Academy &bull; Engineering Excellence &amp; Applied Computing<br>
          Rigorous education for modern software engineers.
        </td>
      </tr>
    </table>
  </div>
</body>
</html>`

	payload := struct {
		From    string   `json:"from"`
		To      []string `json:"to"`
		Subject string   `json:"subject"`
		Text    string   `json:"text"`
		HTML    string   `json:"html"`
	}{s.config.From, []string{m.Recipient}, content.subject, plain.String(), markup}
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
