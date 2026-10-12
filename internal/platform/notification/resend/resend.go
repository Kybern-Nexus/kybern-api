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
	APIKey, From, ActionBaseURL              string
	AdminActionBaseURL, AcademyActionBaseURL string
	AllowLocalHTTP                           bool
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
	c := Config{APIKey: getenv("RESEND_API_KEY"), From: getenv("IDENTITY_EMAIL_FROM"), ActionBaseURL: getenv("IDENTITY_EMAIL_ACTION_BASE_URL"), AdminActionBaseURL: getenv("IDENTITY_EMAIL_ADMIN_BASE_URL"), AcademyActionBaseURL: getenv("IDENTITY_EMAIL_ACADEMY_BASE_URL"), AllowLocalHTTP: getenv("APP_ENV") == "development" || getenv("APP_ENV") == "test" || getenv("APP_ENV") == ""}
	if c.AdminActionBaseURL == "" || c.AcademyActionBaseURL == "" || c.validate() != nil {
		return Config{}, false, ErrConfiguration
	}
	return c, true, nil
}
func (c Config) validate() error {
	if c.ActionBaseURL == "" {
		return ErrConfiguration
	}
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
	for _, base := range []string{c.ActionBaseURL, c.AdminActionBaseURL, c.AcademyActionBaseURL} {
		if base == "" {
			continue
		}
		u, err := url.Parse(base)
		if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || len(base) > 2048 {
			return ErrConfiguration
		}
		local := u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1"
		if u.Scheme != "https" && !(c.AllowLocalHTTP && local && u.Scheme == "http") {
			return ErrConfiguration
		}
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
		preheader  string
		headline   string
		bodyText   string
		path       string
		buttonText string
		footNote   string
		metadata   [][2]string
	}

	var content emailContent
	base := s.config.ActionBaseURL
	adminBase, academyBase := s.config.AdminActionBaseURL, s.config.AcademyActionBaseURL
	if adminBase == "" {
		adminBase = base
	}
	if academyBase == "" {
		academyBase = base
	}
	switch m.Template {
	case "academy.applicant_access.v1", "academy.enrollment.confirmed.v1":
		base = academyBase
	case "workforce.invitation.v1":
		base = adminBase
	case "identity.invitation.v1":
		switch m.Parameters["audience"] {
		case "admin":
			base = adminBase
		case "academy":
			base = academyBase
		case "":
		default:
			return notification.ErrInvalidMessage
		}
	default:
		origin := notification.ActionOrigin(ctx)
		for _, configured := range []string{adminBase, academyBase} {
			u, _ := url.Parse(configured)
			if origin != "" && origin == u.Scheme+"://"+u.Host {
				base = configured
				break
			}
		}
	}
	switch m.Template {
	case "identity.email_verification.v1":
		if m.Action == nil || m.Action.Kind != m.Template {
			return notification.ErrInvalidMessage
		}
		content = emailContent{
			subject:    "Verify your Kybern email",
			preheader:  "Complete your account setup",
			headline:   "Verify your email address",
			bodyText:   "Thank you for joining Kybern. Please verify your email address to complete your account setup and ensure your security credentials are protected.",
			path:       "/verify-email",
			buttonText: "Verify Email",
			footNote:   "This verification link is single-use and expires after 24 hours.",
		}
	case "identity.password_reset.v1":
		if m.Action == nil || m.Action.Kind != m.Template {
			return notification.ErrInvalidMessage
		}
		content = emailContent{
			subject:    "Reset your Kybern password",
			preheader:  "A reset link was requested for your account.",
			headline:   "Reset your password",
			bodyText:   "We received a request to reset the password for your Kybern account. Use the secure link below to choose a new password.\n\nIf you didn’t request a reset, ignore this email. Your current password remains unchanged.",
			path:       "/reset-password",
			buttonText: "Reset your password",
			footNote:   "This password reset link expires after 30 minutes and can only be used once.",
		}
	case "identity.password_setup.v1":
		if m.Action == nil || m.Action.Kind != m.Template {
			return notification.ErrInvalidMessage
		}
		content = emailContent{
			subject:    "Set up your Kybern password",
			preheader:  "Activate your learner access",
			headline:   "Set up your password",
			bodyText:   "Your Kybern account has been created. Click the button below to choose a secure password and activate your access.",
			path:       "/set-password",
			buttonText: "Set Up Password",
			footNote:   "This setup link expires after 24 hours and can only be used once.",
		}
	case "identity.invitation.v1", "workforce.invitation.v1":
		if m.Action == nil || m.Action.Kind != m.Template {
			return notification.ErrInvalidMessage
		}
		content = emailContent{
			subject:    "Your Kybern invitation",
			preheader:  "Workspace invitation",
			headline:   "You have been invited to Kybern",
			bodyText:   "You have been invited to join Kybern. New to Kybern? Create your initial password when you accept. Already have a Kybern account? Choose the existing-account option and confirm your current password to add this role. Your existing password and other roles stay unchanged. Complete any required first-login password change first.",
			path:       "/accept-invitation",
			buttonText: "Accept Invitation",
			footNote:   "This invitation is single-use. Its expiry is shown below.",
		}
		if m.Template == "workforce.invitation.v1" {
			content.subject = "Your Kybern staff invitation"
			content.headline = "Join the Kybern team"
			content.bodyText = "Accept your staff invitation and create your initial password. You will replace it during your first sign-in. Your employee or contractor relationship will become active; application access is granted separately by an administrator."
			content.path = "/accept-staff-invitation"
		}
	case "academy.applicant_access.v1":
		if m.Action == nil || m.Action.Kind != m.Template {
			return notification.ErrInvalidMessage
		}
		content = emailContent{
			subject:    "Continue your Kybern Academy application",
			preheader:  "One link to verify your email and continue your application.",
			headline:   "Your secure link is ready",
			bodyText:   "Use this secure link to confirm your email address and open your Kybern Academy application. If you’ve already started, we’ll take you back to your saved draft.\n\nThis link is private, works once, and expires in 24 hours. If you didn’t request it, you can ignore this email.",
			path:       "/apply/confirm",
			buttonText: "Continue to your application",
			footNote:   "For your security, the link is single-use and expires after 24 hours. We’ll never ask you to send us your password.",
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
			subject := "Your enrollment is confirmed"
			if courseName != "" {
				subject = "Welcome to " + courseName + " - Set up your password"
			}
			content = emailContent{
				subject:    subject,
				preheader:  "Payment received · Your seat is secured · Set up your learner access.",
				headline:   "Your enrollment is confirmed",
				bodyText:   "Welcome to Kybern Academy. Your payment has been received and your place in the upcoming cohort is confirmed.\n\nTo open your learner workspace, set up your password using the secure link below.",
				path:       "/set-password",
				buttonText: "Set up your learner password",
				footNote:   "Your one-time password setup link expires after 24 hours. You can request a new setup link from the sign-in page if it expires.",
				metadata:   meta,
			}
		} else {
			subject := "Your enrollment is confirmed"
			if courseName != "" {
				subject = "Enrollment confirmed: " + courseName
			}
			content = emailContent{
				subject:    subject,
				preheader:  "Payment received · Your seat is secured.",
				headline:   "Your enrollment is confirmed",
				bodyText:   "Welcome back. Your payment has been received and your enrollment is confirmed.\n\nSign in to your learner workspace to see your schedule, course materials, and cohort updates.",
				path:       "/login",
				buttonText: "Go to learner workspace",
				footNote:   "This is an enrollment receipt and welcome message. It does not include a password action because your Kybern account already has a password.",
				metadata:   meta,
			}
		}
	default:
		return notification.ErrInvalidMessage
	}

	// Product branding follows the same trusted routing decision as the action.
	academyEmail := strings.HasPrefix(m.Template, "academy.") ||
		(m.Template == "identity.invitation.v1" && m.Parameters["audience"] == "academy") ||
		(m.Template != "workforce.invitation.v1" && m.Parameters["audience"] != "admin" && base == academyBase && academyBase != adminBase)
	brandName, brandKey := "Kybern Nexus", "nexus"
	if academyEmail {
		brandName, brandKey = "Kybern Academy", "academy"
	}
	brandCopy := func(value string) string {
		return strings.ReplaceAll(strings.ReplaceAll(value, "Kybern Academy", "Kybern"), "Kybern", brandName)
	}
	content.subject = brandCopy(content.subject)
	content.preheader = brandCopy(content.preheader)
	content.headline = brandCopy(content.headline)
	content.bodyText = brandCopy(content.bodyText)
	logoURL, _ := url.Parse(base)
	logoURL.Path, logoURL.RawPath = "/brand/"+brandKey+"-email.png", ""
	logoURL.RawQuery, logoURL.Fragment = "", ""
	from, err := mail.ParseAddress(s.config.From)
	if err != nil {
		return ErrConfiguration
	}
	from.Name = brandName
	brandTagline := "Connected expertise. Practical progress."
	if academyEmail {
		brandTagline = "Live learning. Meaningful work."
	}

	u, _ := url.Parse(base)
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
		metadataHTML.WriteString(`<table role="presentation" cellpadding="0" cellspacing="0" style="width:100%;margin-bottom:20px;border:1px solid #e8e5de;border-radius:10px;background-color:#f8f7f4;border-spacing:0;overflow:hidden;">`)
		for _, item := range content.metadata {
			metadataHTML.WriteString(`<tr><td style="padding:10px 16px;color:#85847b;font-size:12px;font-weight:700;text-transform:uppercase;letter-spacing:0.06em;border-bottom:1px solid #efede7;width:35%;">`)
			metadataHTML.WriteString(html.EscapeString(item[0]))
			metadataHTML.WriteString(`</td><td style="padding:10px 16px;color:#20231f;font-size:13px;font-weight:600;border-bottom:1px solid #efede7;">`)
			metadataHTML.WriteString(html.EscapeString(item[1]))
			metadataHTML.WriteString(`</td></tr>`)
		}
		metadataHTML.WriteString(`</table>`)
	}

	var actionHTML strings.Builder
	actionHTML.WriteString(`<table role="presentation" cellpadding="0" cellspacing="0" style="margin:24px 0 24px 0;"><tr><td><a href="`)
	actionHTML.WriteString(html.EscapeString(link))
	actionHTML.WriteString(`" style="display:inline-block;background-color:#c39a3b;color:#20231f;font-family:-apple-system,BlinkMacSystemFont,'DM Sans','Segoe UI',Roboto,sans-serif;font-size:13px;font-weight:700;text-decoration:none;padding:12px 26px;border-radius:8px;text-align:center;box-shadow:0 1px 2px rgba(0,0,0,0.06);">`)
	actionHTML.WriteString(html.EscapeString(content.buttonText))
	actionHTML.WriteString(` &rarr;</a></td></tr></table>`)

	var footerNoticeHTML string
	if content.footNote != "" {
		footerNoticeHTML = `<p style="margin:0 0 10px 0;color:#85847b;font-size:11px;line-height:1.5;">` + html.EscapeString(content.footNote) + `</p>`
	}
	if m.Action != nil {
		footerNoticeHTML += `<p style="margin:0;color:#9b998f;font-size:11px;line-height:1.4;word-break:break-all;">Direct link fallback: <a href="` + html.EscapeString(link) + `" style="color:#987831;text-decoration:underline;">` + html.EscapeString(link) + `</a></p>`
	} else {
		footerNoticeHTML += `<p style="margin:0;color:#9b998f;font-size:11px;line-height:1.4;word-break:break-all;">Direct link: <a href="` + html.EscapeString(link) + `" style="color:#987831;text-decoration:underline;">` + html.EscapeString(link) + `</a></p>`
	}

	paragraphs := strings.Split(content.bodyText, "\n\n")
	var bodyHTML strings.Builder
	for _, p := range paragraphs {
		if strings.TrimSpace(p) != "" {
			bodyHTML.WriteString(`<p style="color:#5f615a;font-size:13px;line-height:1.6;margin:0 0 14px 0;">`)
			bodyHTML.WriteString(html.EscapeString(p))
			bodyHTML.WriteString(`</p>`)
		}
	}

	markup := `<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1.0">
  <title>` + html.EscapeString(content.subject) + `</title>
</head>
<body style="margin:0;padding:0;background-color:#f6f5f1;font-family:-apple-system,BlinkMacSystemFont,'DM Sans','Segoe UI',Roboto,Helvetica,Arial,sans-serif;-webkit-font-smoothing:antialiased;">
  <div style="background-color:#f6f5f1;padding:36px 16px;">
    <table role="presentation" cellpadding="0" cellspacing="0" style="max-width:540px;margin:0 auto;width:100%;border-collapse:separate;border-spacing:0;overflow:hidden;border-radius:14px;border:1px solid #e8e5de;background-color:#ffffff;">
      <!-- Brand Header -->
      <tr>
        <td style="background-color:#fffefb;padding:24px 28px;border-bottom:1px solid #e8e5de;">
          <img src="` + html.EscapeString(logoURL.String()) + `" width="210" height="75" alt="` + html.EscapeString(brandName) + `" style="display:block;width:210px;height:75px;max-width:100%;border:0;">
        </td>
      </tr>
      <!-- Email Body -->
      <tr>
        <td style="padding:28px 28px 24px 28px;color:#20231f;">
          <!-- Preheader -->
          <p style="margin:0 0 10px 0;font-size:10px;font-weight:700;text-transform:uppercase;letter-spacing:0.14em;color:#987831;">
            ` + html.EscapeString(content.preheader) + `
          </p>
          <!-- Headline -->
          <h1 style="margin:0 0 16px 0;font-size:22px;font-weight:700;line-height:1.25;color:#20231f;letter-spacing:-0.03em;">
            ` + html.EscapeString(content.headline) + `
          </h1>
          <!-- Body Text -->
          ` + bodyHTML.String() + `
          <!-- Metadata Table (if present) -->
          ` + metadataHTML.String() + `
          <!-- CTA Button (Gold #c39a3b) -->
          ` + actionHTML.String() + `
          <!-- Divider -->
          <div style="height:1px;background-color:#e5e2da;margin:22px 0 18px 0;"></div>
          <!-- Security / Expiry Notice -->
          ` + footerNoticeHTML + `
        </td>
      </tr>
      <!-- Footer Note -->
      <tr>
        <td style="border-top:1px solid #e5e2da;background-color:#ffffff;padding:16px 24px;text-align:center;font-size:10px;line-height:1.5;color:#96958d;">
          ` + html.EscapeString(brandName) + ` &bull; ` + html.EscapeString(brandTagline) + `<br>
          Questions? Reply to this email for help.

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
	}{from.String(), []string{m.Recipient}, content.subject, plain.String(), markup}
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
