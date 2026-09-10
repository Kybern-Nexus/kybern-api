# Identity action email delivery and frontend handoff

This increment supplies the Resend adapter for existing Identity invitation,
email-verification and password-reset flows, and exposes first-password setup
requests. It is not a bulk migration mailer or a production-cutover approval.
Historical import remains silent. A recipient starts the recovery journey using
their already imported email; requesting setup never creates a user or grants
roles, employment, CMP access, Academy enrollment or paid access.

## Configuration and enablement

The frontend has not been built. Keep `IDENTITY_EMAIL_ENABLED=false` (the default).
An API key alone does not enable email. Stage secrets only in the ignored local
`.env` or the deployment secret manager; never commit them or place them in
frontend environment variables. Load the variables into the gateway process:

- `RESEND_API_KEY`: backend Resend sending credential. Prefer a V2-specific,
  domain-scoped key before deployment rather than sharing V1's long-term key.
- `IDENTITY_EMAIL_FROM`: a verified sender, e.g. `Kybern <security@your-domain>`.
- `IDENTITY_EMAIL_ACTION_BASE_URL`: deployed frontend origin and optional path
  prefix, with no credentials, query or fragment. HTTPS is required except
  loopback HTTP in development/test. This is not the API/Swagger URL.
- `IDENTITY_EMAIL_ENABLED=true`: explicit opt-in only after the above is ready.

Enabled invalid configuration stops gateway startup. Disabled delivery returns
503 before issuing a new action. `Ready` checks configuration, not provider
connectivity, domain verification or inbox delivery. Resend accepting a message
also does not prove the recipient received it. Before enabling real traffic,
verify the From domain, approve a test recipient, deliver one controlled message,
check the inbox and complete the frontend action. None of that is represented
by the synthetic-provider tests.

## Frontend requirements

Each email links to one of these paths below the configured base URL, with a
`#token=...` fragment. No page is implemented or deployed by this backend PR.

| UI page | User action | API request |
| --- | --- | --- |
| `/verify-email` | Explicitly confirm the email address | `POST /v1/auth/email-verification/confirm` with `{token}` |
| `/reset-password` | Enter a new password | `POST /v1/auth/password-reset/confirm` with `{token, newPassword}` |
| `/set-password` | Enter the first password | `POST /v1/auth/password-setup/confirm` with `{token, newPassword}` |
| `/accept-invitation` | Accept the privileged invitation and enter a password | `POST /v1/identity/invitations/accept` with `{token, password}` |

Parse the fragment into memory, remove it immediately with `history.replaceState`,
and never write the token to local/session storage, logs, analytics, error reports
or query parameters. Disable third-party analytics/scripts on action pages and
review email link tracking before rollout. A page GET must not consume the token:
email scanners may open links. Submit only after the user confirms. Do not
silently auto-login after recovery; direct the user to sign in and honor the
existing mandatory-password-change flow for temporary invitation credentials.

The frontend also needs request forms for verification, reset and first-password
setup: `POST /v1/auth/{email-verification,password-reset,password-setup}/request`
with `{email}`. Give the same "If your account is eligible, check your email"
message for a 202 response; it is not proof of account existence or delivery.
Offer resend/retry guidance, disabled delivery (503), throttling (429), and
expired/used/invalid token (400) states. Use JSON field names exactly as in OpenAPI.
Configure the deployed UI origin in the existing gateway browser policy; use its
cookie, origin and CSRF contract for authenticated follow-up requests.

## Eligibility and failure behavior

A pending imported principal must first verify their address. A first-password
setup request is eligible only when active, verified and without an active
password credential. Existing credential owners use password reset instead.
Unknown, unverified, suspended or already credentialed accounts receive the same
setup 202 without delivery. Successful setup consumes the token and writes an
Argon2id credential in one transaction; replay cannot replace that credential
with the historical imported state. Setup replay is rejected.

Setup delivery failure returns the same public 202 and attempts to revoke the
issued token using a separate two-second cleanup context, even if the caller
disconnected. Monitor cleanup failures: a database outage can prevent revocation;
tokens are still subject to their existing expiry/eligibility checks. Existing
verification/reset/invitation failure and revocation behavior is unchanged.

The adapter uses Resend's fixed HTTPS `/emails` endpoint with one recipient and
allowlisted Identity templates only. It renders plain text and escaped HTML,
passes a stable action-specific idempotency key, refuses redirects, limits each
request to ten seconds, admits at most four concurrent sends per process and
bounds provider responses to 4 KiB. It does not retry automatically or persist
raw tokens. Provider errors/bodies, API keys and tokens are not logged. Existing
Identity security telemetry and issuance/consumption/revocation audit records
remain in use; adapter readiness is deliberately not called delivery evidence.

These process bounds are not a distributed mail quota or per-address abuse
control. Existing gateway rate limiting is optional and fail-open on Redis loss.
Before public rollout, require reviewed distributed recovery/email throttling,
provider quota monitoring, and coordinated V1/V2 sending limits if sharing an
account. A durable bulk dispatch/retry design is a separate migration increment.

## Scope and verification

No schema change: existing reversible Identity recovery migrations store only
token digests and bindings. Unit tests exercise provider envelopes, all four
templates, configuration safety, idempotency, timeouts/concurrency bounds,
redirect rejection, cancellation, malformed responses and safe errors.
`TestIdentityResendJourneyAgainstPostgreSQL` exercises a real HTTP gateway and
real local HTTP provider stub against migrated PostgreSQL: import without email,
verification, first password, login, reset, import replay, uniform acceptance and
failed-send revocation. The real Resend service/inbox and future UI remain
unverified until the above enablement checklist can be performed.

Workforce invitation delivery, Academy applicant links, enrollment notifications
and the general notification worker are not wired by this increment. Do not
enable those consumers with this four-template adapter or describe all platform
email as complete. MIG-003 remains In Progress.

Provider contract: [Resend send email API](https://resend.com/docs/api-reference/emails/send-email)
and [idempotency semantics](https://resend.com/docs/dashboard/emails/idempotency-keys).
