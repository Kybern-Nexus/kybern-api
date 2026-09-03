# Kybern API V2

Kybern API V2 is the backend platform for Kybern Nexus and Kybern Academy.

The application is implemented as a Go modular monolith with strict domain
boundaries and independently runnable API, worker, and migration processes.

## Status

Architecture baseline and implementation planning.

## Repository Processes

The repository is designed to produce three executables:

- `cmd/api-gateway`: the only HTTP ingress used by frontend applications
- `cmd/worker`: outbox consumers and scheduled background work
- `cmd/migrate`: controlled database migration runner

The API, worker, and migration foundations are runnable. Database migrations
are embedded in the migration executable and are never applied during API or
worker startup.

## Local Infrastructure

Docker Compose exposes PostgreSQL on host port `5435` and Redis on host port
`6380`, leaving their conventional host ports available for separately managed
local instances. Copy `.env.example` for matching application defaults, then
start the services with:

```sh
docker compose up -d
```

## Database Migrations

Set `DATABASE_URL`, then run the dedicated process:

```sh
go run ./cmd/migrate up
go run ./cmd/migrate up 1
go run ./cmd/migrate version
go run ./cmd/migrate down 1
```

`up` without a step count applies every pending migration. Both bounded `up`
and `down` commands accept a positive step count; `down` always requires the
count to reduce accidental destructive rollbacks. The command takes a
PostgreSQL advisory lock, records dirty migration state, exits successfully
when there is nothing to apply, and logs the final version and duration.

With the local Compose PostgreSQL service running, validate the complete
migration lifecycle against an isolated temporary database:

```sh
make test-migrations
```

The validation applies the embedded migrations, inspects the resulting schemas,
outbox and Identity tables, checks database-enforced defaults, relationships,
secret lengths, lifecycle states, and indexes, rolls every migration back, and
applies them again. The temporary database is removed when the test finishes.

## Content Profile and Projects

`internal/content` owns the singleton public portfolio profile, normalized
ordered profile sections, and durable project metadata. Public routes expose
only the explicitly public projection and published projects. Administration
routes require a Gateway session, CSRF protection for mutations, and the
`content.manage` permission; projects are unpublished before editing and are
never hard-deleted.

Publication and `content.project.published.v1` commit atomically through the
shared outbox. Run `make test-content` with Compose PostgreSQL on port `5435` to
exercise both the service lifecycle and the authenticated HTTP contract against
fresh fully migrated databases. Public profile and project reads provide strong
ETags and use optional Redis storage on port `6380`; committed Content mutations
invalidate shared generations across Gateway instances. Blog engagement stays
`no-store` because its public projections contain visitor-specific state.

## Content Blog Engagement

`internal/content` also owns a durable manifest for frontend MDX posts plus
privacy-preserving metrics, idempotent post/comment likes, guest or
authenticated comments, immutable edit revisions, and auditable moderation.
Only registered published slugs accept public engagement. The frontend sends a
32-byte base64url `X-Content-Visitor` value and the API persists only its
SHA-256 digest; views count once per UTC day and retrying a like does not change
the counter twice.

Public comment reads expose only the approved, non-hidden revision and never
return user IDs or visitor digests. Editing an approved comment leaves its last
approved body public while the new revision is reviewed. Administration uses
`content.manage` for the post manifest and the separately granted
`content.comment.moderate` permission for moderation and statistics.

Run `make test-content-blog` with Compose PostgreSQL on port `5435` for the real
repository/service and Gateway lifecycles. The Swagger contract exposes these
routes under **Public Blog Engagement** and **Blog Administration**.

## Identity Repositories

`internal/identity` provides PostgreSQL repositories for users and password
credentials. They validate domain models before writing, map normalized-email
and active-credential conflicts to stable errors, support pool or transactional
use, and reject stale lifecycle updates with optimistic `updated_at` checks.
Database errors never include credential hashes or login addresses.

Run `make test-integration` with Compose PostgreSQL and Redis available to test
the repository contract against a freshly migrated isolated database.

## Password Hashing

Identity creates new password credentials with PHC-formatted Argon2id using
`m=19456 KiB`, `t=2`, `p=1`, unique 16-byte salts, and 32-byte derived keys.
Stored parameters are strictly parsed and bounded before verification, and the
derived values are compared in constant time.

V1 bcrypt hashes are supported only for migration. Successful bcrypt
verification returns `NeedsRehash`, allowing the login use case to replace the
credential atomically with a current Argon2id hash. Hashing and verification
errors never include submitted passwords or encoded hashes.

## Durable Sessions

Identity issues distinct 256-bit opaque session and CSRF secrets using the
operating system CSPRNG. Only SHA-256 digests are stored in PostgreSQL; the raw
values are represented by redacting, non-JSON-serializable Go types and must be
explicitly encoded at the cookie or CSRF transport boundary.

`SessionRepository` creates a family and its initial session atomically,
verifies against authoritative session, family, user, credential, and expiry
state, coalesces last-seen updates without extending absolute expiry, rotates a
session through a single-use secret, and supports current-session, family, and
user-wide revocation. Reuse of a superseded secret at the rotation operation
commits family revocation and returns a machine-checkable replay error.

Creation is also available through a caller-owned database transaction so the
login use case can atomically combine a bcrypt-to-Argon2id credential upgrade,
session creation, and later outbox writes. Real PostgreSQL tests cover rollback,
rotation races, replay handling, revocation races, and digest-only storage.

## Gateway Session Authentication

`internal/gateway/httpapi.SessionMiddleware` protects only routes that opt in
through `Require`. It extracts the configured opaque session cookie through the
Gateway browser policy and delegates authoritative verification to Identity
through `internal/gateway/auth.SessionVerifier`. The concrete Identity adapter
maps the result to a minimal Gateway principal containing only stable user and
session identifiers.

Missing or unusable sessions return a non-enumerating HTTP 401 response and a
rejected cookie is cleared. Verification infrastructure failures fail closed
with HTTP 503 without clearing the cookie. Authenticated responses are marked
`Cache-Control: no-store` and vary on `Cookie`; neither responses nor
operational logs contain the raw secret. A real PostgreSQL-backed HTTP test
exercises cookie transport, authoritative verification, principal propagation,
durable revocation, and stale-cookie removal.

## Transactional Outbox

Domain modules enqueue events through `internal/platform/outbox` inside
`database.Pool.WithinTransaction`. The repository constructor requires the
transaction-scoped interface, so a connection pool cannot be passed by mistake:

```go
err := pool.WithinTransaction(ctx, func(tx database.Transaction) error {
    // Persist the business change through tx first.
    _, err := outbox.NewRepository(tx).Enqueue(ctx, event)
    return err
})
```

With the local Compose PostgreSQL service running, verify that business state
and its event commit and roll back together:

```sh
make test-outbox
```

Workers use `outbox.DeliveryRepository` to claim bounded batches. Claims use
row locking with `SKIP LOCKED`, carry a worker owner, and increment the attempt
count. Completion and failure updates succeed only for the current owner.
Failures are scheduled for a future retry until the configured attempt limit
moves the event to terminal `failed`; expired locks can be reclaimed after a
worker crash.

## Worker Runtime

The worker registers an exact handler for each event type it supports and only
claims those registered types. Each claimed batch is handled concurrently.
Handler errors, timeouts, and panics are recorded through the bounded outbox
retry policy; terminal failures are logged for operational follow-up.

Shutdown stops new claims while allowing the active batch to finish. Each
handler receives a configured timeout context and must honor its cancellation.
An empty handler registry is safe and makes no claims, so module handlers can
be added incrementally.

The same worker process runs Academy draft retention from PostgreSQL. A draft
with no activity for `APPLICATION_DRAFT_INACTIVE_AFTER` (30 days by default)
becomes `abandoned` without reserving capacity. It remains explicitly
restartable for `APPLICATION_DRAFT_PURGE_AFTER` (another 30 days by default),
after which the worker atomically deletes its private profile and application
record. Cleanup uses bounded `FOR UPDATE SKIP LOCKED` batches, so multiple
workers may run safely. `APPLICATION_DRAFT_CLEANUP_INTERVAL` defaults to one
hour and `APPLICATION_DRAFT_CLEANUP_BATCH_SIZE` is capped at 100. Payment-pending,
confirmed, expired-payment, withdrawn, and enrolled records are never selected
by this retention job.

The paid-enrollment consumer is always registered. The later
`academy.enrollment.activated.v1` notification consumer is registered only when
a real Platform notification sender is supplied. The
`consulting.lead.created.v1` consumer additionally requires a valid internal
Consulting mailbox. Until OPS-007 configures the provider adapter and delivery
destination, these events remain durable and unclaimed with zero attempts; the
worker does not discard them or create setup secrets it cannot deliver. The
ENR-006 integration journey injects a capture sender, forces one provider
failure, and verifies token revocation, retry delivery, password setup, and
login against real PostgreSQL. The CON-003 integration journey submits a lead
through the real HTTP handler, forces an ambiguous provider result, and proves
that the retry reuses one provider idempotency key and produces one logical
internal delivery.

With the local Compose PostgreSQL service running, validate registration,
dispatch, retries, terminal failure, and unregistered-event isolation against a
fresh migrated temporary database:

```sh
make test-worker
```

## Redis

Redis is optional infrastructure for caching, rate limiting, and worker wake-up
signals. It must never hold the only durable copy of business state. The shared
adapter validates `REDIS_URL` without requiring Redis to be reachable during
process startup and applies bounded connection and command timeouts.

The API Gateway reports PostgreSQL and Redis availability through `/readyz`.
PostgreSQL is required: its failure returns HTTP 503 with `not_ready`. Redis is
optional: its failure returns HTTP 200 with `degraded`, keeping the process
ready while making the outage visible in both the response and structured logs.
If `REDIS_URL` is empty, Redis is disabled and omitted from the dependency
report. Public Content validators still work in that mode, but responses are
resolved from PostgreSQL on every request.

`PUBLIC_CACHE_TTL` bounds Redis response-envelope storage (default `5m`) and
`PUBLIC_CACHE_CLIENT_MAX_AGE` controls the advertised shared cache lifetime
(default `1m`, never greater than the storage TTL). Only successful public
profile, project-list, and project-detail JSON envelopes are stored. Mutations
advance small per-resource generations atomically, so invalidation works across
Gateway instances without Redis scans; old entries expire naturally. Redis
cache failures fail open and are reported by cache group without logging route
keys, public contact values, or response bodies.

With the local Compose Redis service running, validate the adapter against the
real server:

```sh
make test-redis
```

## Integration Test Harness

`internal/testsupport/integration` gives every infrastructure-backed test an
isolated environment. PostgreSQL tests create a uniquely named temporary
database, optionally apply the embedded migrations, and force-drop the database
during test cleanup. Redis tests prefix every script key with a unique namespace
and remove only that namespace during cleanup, so packages can run concurrently
without flushing unrelated local data.

Tests skip in short mode or when their service URL is not configured. With the
Compose services running on PostgreSQL port `5435` and Redis port `6380`, run all
infrastructure integration tests through the shared entry point:

```sh
make test-integration
```

New PostgreSQL integration tests use `integration.NewPostgreSQL`; pass
`integration.WithMigrations(migrations.Files)` when the test needs the current
schema. Redis integration tests use `integration.NewRedis` and create one or
more namespaced clients from the returned harness. Cleanup is automatic through
the Go test lifecycle, including when a test fails.

The Identity API end-to-end suite runs the real Gateway handler chain and
production Identity services against an isolated, fully migrated PostgreSQL
database. A capture-only notification adapter stands in for the future email
provider, so invitation and recovery tokens are available only at the delivery
boundary and never through HTTP responses. The suite covers administrator and
student sessions, CSRF and cookie rotation, privileged instructor invitations,
first-login password replacement, authorization denial and invitation
revocation, email verification, password reset, session revocation, single-use
tokens, durable audit/domain events, and secret-safe responses and logs.

With Compose PostgreSQL available on port `5435`, run only this journey with:

```sh
make test-identity-e2e
```

The paid-enrollment end-to-end suite drives a real HTTP client and browser
cookie jar through the public catalogue, passwordless application access,
resumable form, idempotent checkout, signed Paystack webhook, outbox worker,
student provisioning, retried setup notification, first-password creation,
login, and selected-course access. It also proves webhook and application
replays stay single-row and that failed or consumed setup links cannot be used.
Run this complete Milestone 3 journey against Compose PostgreSQL on port `5435`:

```sh
make test-enrollment-e2e
```

The test creates and force-drops its own temporary database; it does not add
users, sessions, tokens, or outbox events to the main `kybern_v2` database.

The Workforce integration suite exercises invitation-to-active onboarding,
simultaneous business arms, suspension/reactivation/offboarding, coarse access
grant and revocation, concurrent command convergence, and the real Gateway
authorization intersection. It also forces an outbox insert failure to prove
that Workforce state rolls back with its identifier-only event. Run it against
Compose PostgreSQL on port `5435` with:

```sh
make test-workforce
```

GitHub Actions runs three independent CI jobs on pull requests and pushes to
`main`:

- `backend` runs formatting, vetting, OpenAPI validation, unit/race tests, and
  command builds without external services.
- `migrations` starts PostgreSQL 17 and validates the full reversible migration
  lifecycle against a temporary database.
- `integration` starts PostgreSQL 17 and Redis 7 and runs every infrastructure
  integration test through the shared harness under Go's race detector.

The service jobs use health checks before test steps begin and have a ten-minute
timeout. Their credentials and databases exist only inside the disposable CI
service containers; local Compose continues using host ports `5435` and `6380`.

## Metrics and Trace Context

`internal/platform/telemetry` owns the OpenTelemetry providers and their
lifecycle. The Gateway uses W3C `traceparent`, `tracestate`, and `baggage`
headers to continue an incoming distributed trace and creates one server span
for every HTTP request. Structured request, recovery, readiness, and rate-limit
logs include `trace_id` and `span_id` whenever a valid trace context is present;
`X-Request-ID` remains the caller-visible correlation identifier.

The Gateway exposes Prometheus-compatible metrics at `/metrics`, including Go
runtime, process, and standard OpenTelemetry HTTP server metrics such as request
duration and active requests. Identity security outcomes are exposed as
`kybern_identity_security_operations_total`, labelled only by bounded operation,
outcome, and safe reason code; Workforce outcomes use
`kybern_workforce_operations_total` with the same bounded-label rule. The
Workforce request span carries the matching operation, outcome, and reason.
Identifiers, IP addresses, user agents, emails, and secrets never become metric
labels. Health, readiness, and metrics routes are exempt from public rate
limiting so platform probes and scrapes cannot consume a user quota.
`OTEL_SERVICE_NAME` configures the telemetry resource name and defaults to
`kybern-api-gateway`; `APP_ENV` supplies the deployment environment.

The OpenTelemetry SDK honors its standard `OTEL_TRACES_SAMPLER` and
`OTEL_TRACES_SAMPLER_ARG` environment variables. FND-015 intentionally does not
configure an external trace exporter: local and CI operation require no cloud
service, while OPS-010 can attach OTLP or CloudWatch export without changing
Gateway handlers or business modules.

## Browser Session Security

The Gateway owns one browser policy for session cookies, credentialed CORS,
trusted origins, and CSRF validation. Production startup fails unless the
session cookie is `Secure`, uses a `__Host-` name, and every trusted frontend
origin is HTTPS. Session cookies are always host-only, `HttpOnly`, `Path=/`,
and explicitly `SameSite=Lax` or `SameSite=Strict`; `SameSite=None` is rejected
until a cross-site architecture and threat review approves it.

Local HTTP development uses the visibly different `kybern_local_session` name
with `Secure=false`. Configure the boundary with:

- `SESSION_COOKIE_NAME`;
- `SESSION_COOKIE_SECURE`;
- `SESSION_COOKIE_SAME_SITE`; and
- comma-separated `TRUSTED_FRONTEND_ORIGINS`.

The local trusted-origin default is `http://localhost:3000`. Production has no
origin default and requires an explicit allowlist. Credentialed CORS reflects
only an exact configured origin and never emits a wildcard. Its preflight
allowlist is limited to the API methods and headers used by Kybern clients.

Session secrets are read only from the configured cookie. Unsafe browser
requests must additionally pass exact origin validation and provide the
session-bound CSRF secret in `X-CSRF-Token`; an explicit `Sec-Fetch-Site:
cross-site` is rejected as defense in depth. Authentication routes will invoke
these transport operations before invoking state-changing Identity use cases.

## Identity HTTP API

The Gateway publishes the Identity surface under `/v1/auth` and
`/v1/identity/invitations`. Login and refresh responses return a session-bound
CSRF token while the independent opaque session secret is written only to the
configured `HttpOnly` cookie. Current-user reads require the cookie;
refresh, logout, first-login password changes, invitation issue, and invitation
revocation additionally require the API's own origin or an explicitly trusted
frontend origin and a matching
`X-CSRF-Token`. Identity verifies the CSRF token against the digest stored with
the durable PostgreSQL session, so neither the digest nor session state crosses
into Gateway transport models.

Invitation, password-reset, first-password setup, and email-verification raw
tokens are handed only to the `IdentityDelivery` port. They are never encoded
in an HTTP response or written to logs. The API Gateway currently starts
without a notification adapter: token-issuing endpoints therefore fail closed
with HTTP 503 before creating state, while login, current-user, refresh, logout,
invitation acceptance, password-reset confirmation, first-password setup
confirmation, and email-verification confirmation remain available. A later
notification adapter can satisfy the port without changing the Identity HTTP
contract.

All Identity request bodies are bounded and decoded strictly as
`application/json`; unknown fields and multiple JSON values are rejected. The
Gateway derives client addresses only from the direct network peer and ignores
forwarded-address headers until a trusted-proxy policy exists. Identity
responses use `Cache-Control: no-store`, standard API envelopes, and stable
transport-safe error codes.

## Distributed Rate Limiting

When `REDIS_URL` is configured, the Gateway applies a shared fixed-window rate
limit to all non-operational HTTP paths. The default public policy allows 120
requests per minute and is configurable with `RATE_LIMIT_REQUESTS` and
`RATE_LIMIT_WINDOW`. `/healthz`, `/readyz`, and `/metrics` are always exempt so
infrastructure probes and metric scrapes cannot exhaust public request quota.

The Gateway partitions the public policy by the direct peer IP address and
hashes that identity before using it in a Redis key. It deliberately ignores
forwarded-address headers until a trusted-proxy policy is configured, preventing
clients from bypassing limits with spoofed headers. All Gateway instances use
the same atomic Redis Lua counter, so quota is enforced across the deployment
rather than per process.

Allowed responses include `X-RateLimit-Limit`, `X-RateLimit-Remaining`, and
`X-RateLimit-Reset`. Exhausted quota returns HTTP 429 with `Retry-After` and the
`RATE_LIMIT_EXCEEDED` error code. The public policy fails open during an
optional Redis outage and emits a structured error log; traffic continues while
`/readyz` reports Redis as unavailable. If `REDIS_URL` is intentionally empty,
distributed rate limiting is disabled and the startup log makes that explicit.

## API Response Envelopes

Every JSON success response uses a top-level `data` member. Handlers that need
pagination or other transport metadata add a top-level `meta` member. HTTP 204
responses remain bodyless.

```json
{
  "data": {
    "id": "resource-123"
  },
  "meta": {
    "total": 1
  }
}
```

Every JSON failure uses a top-level `error` member with a stable machine-readable
`code`, a safe human-readable `message`, and optional structured `details`.
Internal errors are logged but never copied into the public message.

```json
{
  "error": {
    "code": "VALIDATION_FAILED",
    "message": "The request is invalid.",
    "details": {
      "email": "is required"
    }
  }
}
```

Health, readiness, rate-limit failures, panic recovery, unknown routes, and
unsupported methods all use these envelopes. `X-Request-ID` remains the
correlation identifier for every response. If a handler supplies data that
cannot be encoded as JSON, the Gateway safely falls back to an HTTP 500
`INTERNAL_ERROR` envelope before writing the response.

## OpenAPI Contract

`api/openapi.yaml` is the authoritative HTTP contract. The Gateway serves the
same embedded file at `/openapi.yaml` and interactive Swagger UI at `/docs`.
Validate the contract locally with:

```sh
make openapi-validate
```

Pull requests also compare the contract with the target branch and fail when
`oasdiff` identifies a breaking change. To run the same comparison locally:

```sh
OPENAPI_BASE_REF=origin/main make openapi-compat
```

The paid-enrollment contract includes public open-cohort/course catalog reads,
permission-checked cohort/course/curriculum administration, passwordless
email-verified and returning applicant access, resumable draft/progress operations, bounded
seat submission/renewal/withdrawal, and server-priced Paystack checkout. The
Swagger request bodies intentionally contain no client-selected payment amount
or checkout email. Notification delivery must be configured before requesting
an applicant-access link; the confirmation and application routes remain
provider-neutral.

Academy administration reporting uses permission-checked, query-time PostgreSQL
views for course rollups and enrollment progress. Reports are bounded and expose
their statement timestamp. Academy does not join Billing or Identity tables for
revenue, email, or account data; those sources remain behind their owning module
boundaries.

## API Gateway

Frontend applications communicate only with the API Gateway. The gateway owns:

- HTTP routing and API versioning
- Request IDs, W3C trace context, metrics, logging, recovery, and response policy
- CORS and trusted-proxy policy
- Distributed rate limiting
- Session-cookie extraction and session enforcement
- Authentication context propagation

Identity remains the source of truth for users and sessions. The gateway
validates sessions through an Identity port; it does not own credentials or
session records. Business modules remain responsible for domain authorization.

The API is a modular monolith. A module owns its domain model, use cases,
database schema, API surface, and events. Modules must not query another
module's tables or import another module's internal implementation.

## Product Scope

Included:

- Shared identity and access management
- Kybern Academy
- Academy billing
- Consulting leads and engagement workflows
- Public content management
- Platform administration
- Notifications, media, audit, events, and observability

Excluded:

- Kybern CMP
- Guardrail CLI

CMP and Guardrail are independent products and integrate with this platform
only through explicitly versioned contracts if required in the future.

## Architecture Documentation

- [Platform overview](docs/architecture/overview.md)
- [Domain boundaries](docs/architecture/domain-boundaries.md)
- [Identity domain models](docs/architecture/identity-models.md)
- [Repository strategy](docs/architecture/repository-strategy.md)
- [V1 migration baseline](docs/migration/v1-capability-matrix.md)
- [Initial event catalogue](docs/architecture/event-catalogue.md)
- [Architecture decisions](docs/adr/README.md)
- [Implementation plan and progress](docs/implementation/plan.md)
