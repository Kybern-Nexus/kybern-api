# ADR-0007: Use Identity-Owned Password Authentication and Opaque Sessions

Status: Accepted

## Context

Kybern needs one identity system for administrators, students, instructors, and
future product users. The independently deployed frontend applications all use
the API Gateway, while Identity remains the source of truth for users,
credentials, account state, and sessions.

V1 has separate administrator and student login flows, bcrypt password hashes,
and refresh tokens. V2 must consolidate those identities without migrating live
V1 sessions or exposing credential and session concerns to business modules.

The design must support immediate revocation, safe session rotation, browser
clients, future multi-factor or federated authentication, and a later
microservice extraction without making Redis or a monitoring vendor part of the
security boundary.

## Decision

### Identity and responsibility

Identity owns authentication, credentials, durable sessions, account status,
platform roles, and permission evaluation in the `auth` schema. One user may
participate in multiple Kybern products without receiving a separate login for
each product.

The API Gateway extracts the session cookie and verifies it through the
Identity `SessionVerifier` application port. It never reads Identity tables or
verifies password hashes itself. A successful verification produces a minimal
transport principal containing stable user and session identifiers, plus the
Identity-owned temporary-password restriction.

Authentication answers who the caller is. The owning business module still
decides whether that principal may perform a domain action. Frontends are never
trusted to enforce authorization.

### Password authentication

Email and password are the initial interactive authenticator. Passwords are
submitted only over TLS and are handled only by Identity use cases.

New and changed passwords are hashed with Argon2id using versioned parameters
that can be increased over time. Existing V1 bcrypt hashes are identified by
their algorithm metadata, verified only for migration compatibility, and
replaced atomically with an Argon2id hash after the next successful login. V1
sessions and refresh tokens are not migrated.

Password creation and verification:

- never store or log plaintext, reversible ciphertext, or fast password hashes;
- use a unique salt through the selected password-hashing format;
- require newly chosen passwords to contain at least 15 characters for the
  initial single-factor flow and support at least 64 Unicode characters;
- check new passwords against a blocklist of common or compromised values;
- do not impose character-class composition rules or periodic password changes;
- force a change when compromise or an administrative first-login policy
  requires it; and
- use non-enumerating public responses for login, recovery, and invitation
  flows.

Transitional login continues to accept the input lengths V1 allowed so an
existing user is not locked out before bcrypt verification. The new password
policy applies when that user next chooses or is required to choose a password;
successful legacy verification still rehashes the exact submitted value with
Argon2id.

Password-reset, email-verification, invitation, and recovery secrets follow the
same storage rule as session secrets: random, purpose-bound, short-lived,
single-use values whose plaintext is never stored.

### Opaque server-side sessions

First-party browser clients use opaque server-side sessions. Kybern will not
put identity claims, roles, permissions, or expiry policy into a browser JWT.
There is no browser access-token/refresh-token pair.

At authentication, Identity creates a cryptographically random session secret
with at least 256 bits of entropy. The client value is meaningless and contains
no user data. PostgreSQL stores only a one-way digest of the secret together
with the session's durable metadata; raw session secrets must not appear in the
database, logs, traces, metrics, events, or API response bodies.

PostgreSQL is the source of truth for active, expired, superseded, and revoked
sessions. Session verification fails closed when authoritative state cannot be
verified. Redis may later cache bounded verification results, but it cannot be
the only session store and stale cache entries must never extend a revoked or
expired session.

Every session has server-enforced idle and absolute expiry. The concrete
durations are configuration owned by Identity and may be stricter for
administrative access, but neither deadline can be extended by changing a
client cookie. Activity updates may be coalesced to avoid a database write on
every request.

Identity rotates the session secret:

- after login;
- through the explicit session-refresh use case;
- after password, role, permission, or other privilege changes; and
- after recovery or another elevated-risk authentication event.

Rotation is atomic: the replacement becomes active while the old secret is
made unusable. A secret accepted by the refresh operation is single-use. Replay
of that superseded secret at the refresh operation revokes its session family
and emits a security event; an ordinary in-flight request that loses a rotation
race fails authentication without being treated as proof of replay. Logout
revokes the current session; logout-all, password compromise, account
suspension, and administrative revocation invalidate every affected session.

Client IP address and user-agent data may be recorded for audit and anomaly
detection, but ordinary network or browser changes do not silently become an
authentication factor.

### Browser cookie and request policy

The production session secret is sent only in a host-only cookie using a
`__Host-` name, `Secure`, `HttpOnly`, `Path=/`, and an explicit `SameSite`
policy. It has no `Domain` attribute. Local HTTP development may use a clearly
different non-production cookie name and may disable `Secure`; production
configuration must reject that relaxation.

The default production policy is `SameSite=Lax`. First-party frontends and the
Gateway should be deployed within a compatible same-site boundary. A genuinely
cross-site client requires an explicit architecture and threat review rather
than weakening the platform cookie globally to `SameSite=None`.

Cookie attributes are defense in depth, not the complete CSRF control. All
state-changing browser requests must:

- use an unsafe HTTP method; safe methods never change server state;
- originate from an explicitly configured trusted frontend origin; and
- carry a session-bound CSRF value in a custom header.

The Gateway enforces the origin and CSRF policy before dispatching to a module.
Fetch Metadata headers may provide an additional rejection signal but do not
replace the origin and token checks. CORS never uses a wildcard origin together
with credentials.

Session secrets are accepted only from the configured cookie. They are never
accepted through a URL, query string, request body, or general-purpose bearer
header. Non-browser and service-to-service authentication will use a separately
designed credential type rather than reusing browser sessions.

### Audit and operational handling

Identity records security-relevant outcomes including login success and
failure, session creation, rotation and revocation, password and recovery
changes, role or permission changes, and suspicious replay. Audit records use
stable identifiers and safe reason codes, never credentials or raw secrets.

Rate limits apply to credential verification and recovery independently of the
Gateway's general public request quota. Redis can coordinate those limits, but
security-sensitive operations must fail safely when their required durable
controls are unavailable.

## Consequences

- A database lookup, or a revocation-safe bounded cache lookup, is required to
  authenticate a request.
- Sessions can be revoked immediately without maintaining a JWT denylist.
- Database disclosure does not directly reveal usable session secrets.
- Password hashing parameters and legacy algorithms can evolve per credential.
- Cookie-based browser sessions require explicit CORS, origin, and CSRF policy.
- Gateway authentication remains separate from module authorization.
- Multi-factor authentication and external identity providers can be added as
  Identity authenticators without changing the Gateway principal contract.
- Session persistence and verification must be designed carefully for
  concurrency, rotation races, replay detection, and cleanup.

## Rejected alternatives

### Stateless browser JWTs

Rejected because immediate revocation, account suspension, privilege changes,
and secure rotation would require short expiries plus refresh state or a
denylist, recreating server-side session state while exposing claims to the
browser.

### Redis-only sessions

Rejected because Redis is optional infrastructure and is not a durable source
of truth in the platform architecture.

### Tokens in browser storage or URLs

Rejected because JavaScript-readable storage increases the effect of XSS, and
URLs leak secrets through history, logs, analytics, and referrer data.

### Separate administrator and student identity systems

Rejected because it preserves V1 duplication, complicates cross-product roles,
and creates conflicting account and recovery state.

### Mandatory external identity provider in the first release

Rejected because it introduces a vendor and network dependency before the V1
identity migration is complete. Federation remains a future Identity adapter.

## Implementation sequence

- IDN-002 defines the user, credential, role, permission, session, session
  family, and one-time-secret models required by this decision.
- IDN-003 creates the reversible `auth` schema migrations.
- IDN-005 implements Argon2id and transitional bcrypt verification.
- IDN-006 implements durable session creation, verification, rotation,
  revocation, expiry, and replay handling.
- IDN-007 implements login, logout, refresh, and current-user use cases.
- IDN-008 implements the cookie, origin, CORS, and CSRF policy at the Gateway.
- IDN-009 implements roles and permission evaluation.
- IDN-011 implements password reset and email verification.
- IDN-013 adds the audit events and security telemetry required above.

## References

- [NIST SP 800-63B, Authentication and Authenticator Management](https://pages.nist.gov/800-63-4/sp800-63b.html)
- [OWASP Password Storage Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Password_Storage_Cheat_Sheet.html)
- [OWASP Session Management Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Session_Management_Cheat_Sheet.html)
- [OWASP Cross-Site Request Forgery Prevention Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Cross-Site_Request_Forgery_Prevention_Cheat_Sheet.html)

## First-login enforcement — 2026-10-10

The user approved exposing `mustChangePassword` on GET `/v1/auth/me`. Identity
reads the active credential policy during both session and browser-mutation
verification. Credential lookup failures fail closed; accounts without an
active password credential keep their existing session lifecycle.

Gateway product wrappers reject a restricted principal with HTTP 403 and
`PASSWORD_CHANGE_REQUIRED`, without deleting the cookie. Explicit lifecycle
wrappers allow only current-user inspection, first-login password replacement,
refresh and logout. Mutation exemptions retain origin/CSRF checks. Public
routes remain independent of cookie state. Replacing the password still revokes
all existing sessions and requires sign-in again. Frontends derive this gate
from the server response; browser preferences do not grant product access.


### Workspace access and CSRF recovery (2026-10-14)

Identity sessions remain shared across the first-party workspaces. Authentication
alone does not admit a user to a workspace shell. GET `/v1/auth/workspaces`
composes Identity roles, Workforce activity and Academy enrollment eligibility:
learner access needs an enrollment, while instructor/admin access needs the
explicit corresponding role and an active staff relationship. Product APIs
retain their existing exact-resource permission checks. Multi-role users choose
from their permitted workspaces; current-browser sign-out revokes the shared
session, not the user's other devices.

GET `/v1/auth/csrf` requires a valid session and an explicit trusted browser
Origin, rejects cross-site fetches, and returns a private, no-store CSRF token.
Identity derives that token with HMAC-SHA256 keyed by the opaque session secret
and the fixed domain `kybern:browser-csrf-recovery:v1`. It is not a session
credential and cannot recover the cookie. Identity accepts this session-bound
token alongside the existing random login token. Both still require the normal
trusted-origin and custom-header checks. Revoked/expired/rotated sessions reject
both tokens. Recovery does not rotate a cookie, mutate permissions, or expose a
durable digest; it therefore avoids refresh/replay races between workspaces.

Frontend CSRF values stay in memory. Reloads and newly opened apps recover a
value from the authenticated endpoint. A rejected-CSRF mutation may retry once
only after token recovery, because the Gateway rejected it before dispatching
the operation. Authentication failures and arbitrary server/network failures
are not retried as successful mutations. Active frontends recheck authentication
on window focus and discard account-scoped query data on sign-out.

Email-verified applicant sessions also support private, trusted-origin CSRF recovery. The application recovery endpoint follows the same Identity-first cookie precedence as application mutations; applicant-only recovery is used for ending an applicant session. Clients resolve that audience in memory for each application mutation so reloads and mixed applicant/account sessions do not select the wrong nonce.

### Superseding the shared browser session

Admin and Academy use independent opaque HttpOnly cookies, named from SESSION_COOKIE_NAME with _admin and _academy suffixes. The Gateway uses exact trusted Origin mappings from ADMIN_SESSION_ORIGINS and ACADEMY_SESSION_ORIGINS (defaulting to the corresponding configured email app base URLs). Ambiguous mappings fail startup; unmapped/missing Origins cannot select a session. App cookies never fall back to the legacy shared cookie. Authentication, CSRF recovery, rotation, rejected-session clearing and logout select the same app cookie. Applicant sessions are Academy-only. Origin chooses a browser credential, not authorization. Password replacement/reset still revoke all account sessions as security operations, while ordinary logout ends only the selected session. After rollout users sign in once per app; legacy cookies can expire naturally.
