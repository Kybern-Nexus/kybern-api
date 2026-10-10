# Domain Boundaries

## Boundary Rules

Every module owns:

- Domain entities and business rules
- Application use cases
- Ports required by those use cases
- Database schema and migrations
- HTTP endpoints
- Published and consumed events
- Cache key namespace
- Module telemetry

Modules may communicate through:

- Narrow application ports for synchronous operations
- Immutable events for asynchronous reactions
- Stable identifiers and explicit data-transfer types

Modules must not:

- Query another module's tables
- Import another module's adapters or repositories
- Reuse another module's domain entities
- Depend on Redis for durable state
- Embed external-provider logic in domain code

## Application orchestration

`internal/orchestration` coordinates vertical slices that cross module
boundaries. It may depend on module application ports and immutable event DTOs,
but owns no tables or domain entities and cannot bypass an owning use case.

`internal/orchestration/v1import` is a scoped historical-import coordinator.
It reads the pinned V1 snapshot, obtains actor authorization through Identity,
and calls Consulting's validated historical intake boundary. Consulting owns
the target SQL and shares its intake constructor with live submissions. The
coordinator writes only platform legacy-ID mappings and commits each mapping
with its domain record in one transaction. Historical imports do not publish
live enquiry notifications. No other module's ETL adapter is implemented yet;
see [the importer contract](../migration/import-runner.md).

The initial paid-enrollment handler consumes
`billing.payment.received.v1`, acknowledges partial payments without granting
access, and for a fully paid Academy application converges these idempotent
steps:

1. Academy confirms the reserved seat and creates one pending enrollment;
2. Identity grants the existing active user the `academy.student` role; and
3. Academy activates that exact enrollment through its non-admin Billing-event
   boundary.

Each module mutation and its own outgoing event remain locally atomic. The
cross-module sequence is intentionally a retryable saga: a crash or later-step
failure leaves completed earlier steps durable, and replay resumes without
duplicates. The Platform worker claims only registered event types and owns
bounded retry and terminal-failure telemetry.

## API Gateway

Public ingress: `cmd/api-gateway`

Owns:

- HTTP routing
- API versioning
- Request and trace context
- Structured access logs
- Panic recovery and public error policy
- CORS and trusted-proxy policy
- Request-size and timeout policies
- Distributed rate limiting
- Session-cookie extraction
- Authentication enforcement
- Propagation of an authenticated principal to module transports

Does not own:

- Users, credentials, or session records
- Product roles and permission rules
- Academy access decisions
- Financial rules
- Business workflows

Identity owns sessions and exposes a verification port. The Gateway uses that
port and may cache verification data through a replaceable adapter.

Protected HTTP routes opt in to the Gateway session middleware explicitly.
The middleware reads the opaque secret only through the browser policy, calls
Identity through the narrow verification port, validates the returned stable
identifiers, and adds only the user and session IDs to the request context.
Business handlers never receive or re-parse the raw secret. Public and
operational routes are not wrapped, so their availability does not depend on
session storage merely because a browser carries a cookie.

Missing, malformed, expired, superseded, and revoked sessions produce the same
public `401 AUTHENTICATION_REQUIRED` response. Rejected malformed or unusable
cookies are expired in the browser. An Identity or PostgreSQL availability
failure produces `503 AUTHENTICATION_UNAVAILABLE` and leaves the cookie intact
so an infrastructure incident does not destroy a valid client session. Logs
record only safe outcome and correlation fields; raw session secrets are never
logged, traced, measured, or returned.

The Gateway's browser-security policy owns the session-cookie transport and is
the only boundary allowed to extract a browser session secret. Production uses
a host-only `__Host-` cookie with `Secure`, `HttpOnly`, `Path=/`, and explicit
`SameSite=Lax` or `SameSite=Strict` attributes. Local insecure HTTP uses a
distinct cookie name so production protections cannot be relaxed accidentally.

Credentialed CORS uses an exact origin allowlist and never combines credentials
with a wildcard. Unsafe browser requests additionally require that trusted
origin and a constant-time comparison against the session-bound CSRF value in
the `X-CSRF-Token` header. Fetch Metadata is an additional rejection signal,
not a replacement for origin or token validation. Business modules do not
parse cookies, implement CORS, or choose CSRF rules.

The Gateway determines whether a caller is authenticated. The owning business
module determines whether that caller is allowed to perform a domain action.

## Identity

Schema: `auth`

Owns:

- Users
- Credentials
- Sessions
- Roles
- Permissions
- Account status
- Caller-owned basic account names (first, last and display name)
- Password recovery
- Email verification
- Invitations

Does not own:

- Academy enrollment
- Student progress
- Payment status
- Kybern employment or contractor lifecycle
- Membership in Kybern business arms
- Independent-product client or project assignments
- Enterprise cloud accounts

Identity recognizes product roles without importing product domain models.
The executable model and persistence requirements are documented in
[`identity-models.md`](identity-models.md) and follow ADR-0007.

Identity's namespaced roles and permissions may provide a coarse entry grant
for an independently deployed Kybern product. The product still owns its
resource-specific authorization. Federation must use a versioned protocol
contract and must not expose Identity tables or first-party browser sessions.

## Workforce

Schema: `workforce`

Owns:

- The relationship between a stable Identity user and Kybern as a worker
- Employee and contractor lifecycle state
- Time-bounded membership in Academy, Consulting, Contracting, and Staffing
- Workforce onboarding and offboarding orchestration
- Evidence used to grant or revoke staff-only application access

Does not own:

- Users, credentials, sessions, roles, or permissions
- Student, instructor, or alumni product profiles
- Payroll, benefits, performance management, or applicant tracking
- Consulting leads, contracts, proposals, or financial terms
- CMP organizations, client projects, environments, or project assignments
- External client identities or organization credentials

One worker may belong to several Kybern arms concurrently. Ending an arm
membership, a client assignment, or the complete Workforce relationship are
separate operations. Workforce references the Identity user by stable ID and
uses Identity through narrow application ports; it never queries `auth` tables.

An active Workforce relationship is necessary but not sufficient for access to
an internal independent product. Identity holds the explicit coarse product
grant, while that product enforces its own client and project scope. See
[ADR-0008](../adr/0008-workforce-and-independent-product-access.md) and the
executable [Workforce models](workforce-models.md).

## Academy

Schema: `academy`

Owns:

- Courses
- Cohorts
- Course instructor assignments
- Course applications
- Enrollments
- Curriculum versions and reviews
- Curriculum weeks and materials
- Class sessions
- Attendance
- Assignments
- Submissions, grading, scores, and feedback
- Break-It Labs
- Lab submissions and review
- Discussion threads, replies, reactions, mentions, and endorsements
- Student preferences and disciplinary state
- Capstones
- Graduation
- Alumni profiles
- Academy waitlist state

Academy consumes financial outcomes from Billing. It does not process or store
gateway transactions as its source of truth.

## Billing

Schema: `billing`

Owns:

- Payment intents
- Transactions
- Gateway references
- Webhook receipts
- Invoices
- Installment plans
- Payment allocation
- Refunds
- Manual-payment records
- Financial reconciliation

Billing is the only financial source of truth. Product modules may store
derived access or entitlement state resulting from Billing events.

The initial Billing core separates a business payment obligation from its
collection attempts, immutable receipts, and settlement allocations. See
[`billing-models.md`](billing-models.md). Provider payloads and webhook receipts
remain adapter/persistence concerns rather than financial domain entities.

## Consulting

Schema: `consulting`

Owns:

- Consulting leads
- Engagement enquiries
- Lead status and assignment
- Service enquiries
- Future proposal and engagement workflows

Lead intake and its privacy/idempotency rules are detailed in
[`consulting-models.md`](consulting-models.md). Public capture does not create an
Identity account, and lead email is not treated as a uniqueness constraint.

Does not own:

- CMP organizations, cloud environments, telemetry, or provisioning
- Guardrail licenses, policies, telemetry, or API keys
- Marketing page content

## Content

Schema: `content`

Owns:

- Public profile
- Projects and case studies
- Blog engagement metrics
- Registered blog-post manifests, comment revisions, and moderation evidence
- Public content metadata

MDX source files may remain in the relevant frontend repository. Content owns
dynamic state and administrative metadata exposed through the API. Public
profile sections are normalized, ordered Content rows; projects use explicit
draft, published, and unpublished states rather than deletion. Identity user
IDs are retained only as cross-module audit references, and administrative
access is delegated through the `content.manage` permission boundary. Blog
moderation uses the narrower `content.comment.moderate` permission; public
visitor credentials are one-way digested and never resolved through Identity. See
[`content-models.md`](content-models.md).

## Admin

Schema: `admin`

Owns:

- Platform configuration
- Admin-specific saved views
- Cross-domain reporting projections
- Operational replay requests

Admin workflows invoke owning-module use cases. Admin must not query or mutate
another module's tables directly.

## Platform Capabilities

Schemas: `shared`, plus infrastructure-specific storage where documented.

Provides:

- Transactional outbox
- Event delivery and retry
- Audit infrastructure
- Email and Telegram adapters
- S3 media adapter
- Logging, metrics, and tracing
- Rate limiting
- Clock and identifier ports

Platform packages contain no product business rules.

The notification port accepts a generic template key, bare recipient address,
bounded string parameters, event correlation ID, attempt-specific idempotency
key, and an optional protected one-time action. Product-specific selection and
record loading remain in orchestration. Provider adapters must explicitly read
the action secret at the final handoff, must not log or retain it, and belong to
OPS-007/CON-003 rather than an Academy package.

## Future Independent Products

### CMP

CMP remains an independent platform. A future integration may use identity
federation, organization references, and product entitlements through versioned
contracts.

### Guardrail

Guardrail remains an independent open-source CLI. V2 may expose public product
metadata or links, but does not own its configuration, execution, policies, or
release lifecycle.
