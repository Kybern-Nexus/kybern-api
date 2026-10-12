# Identity Domain Models

## Purpose

This document records the persistence-neutral Identity model implemented in
`internal/identity`. It translates ADR-0007 into executable types and
invariants that IDN-003 must preserve in the `auth` schema.

The Go models are the domain contract. Database rows, API payloads, and Gateway
principals are separate representations and must map through explicit adapters.

## Model relationships

```text
User
  |-- Credential (initially one active password credential)
  |-- RoleAssignment -- Role -- RolePermission -- Permission
  |-- SessionFamily -- Session
  `-- OneTimeSecret
```

Product records such as Academy enrollments and Billing transactions refer to
the stable user ID. They do not extend the Identity user row or import the
Identity model package.

## Users

One `User` represents the same human across Kybern products. Identity owns the
login address, account status and a caller-owned basic account profile.
Product profiles remain in their owning modules.

The model stores both the trimmed display email and its lowercase normalized
form. The normalized value is the login and uniqueness key. User states are:

- `pending`: created but not yet fully activated;
- `active`: allowed to authenticate;
- `suspended`: temporarily denied authentication; and
- `deactivated`: no longer allowed to authenticate.

Status and email-verification timestamps must stay within the user record's
creation/update timeline. Deactivation is represented as state rather than a
hard delete so financial, audit, and learning records retain a stable subject.

## Credentials

`Credential` is an Identity-owned authenticator record. The initial kind is
`password`, with explicit `argon2id` and transitional `bcrypt` algorithm
metadata. Credential lifecycle is independent from user lifecycle and supports
active or revoked state plus the administrative first-login password-change
flag.

`PasswordHash` is intentionally difficult to expose accidentally. Normal Go
formatting produces `[REDACTED]`, JSON serialization fails, and a repository
must call `Encoded` explicitly when binding the protected value to storage.
The same protection applies to session and one-time-secret digests.

`PasswordHasher` creates PHC-formatted Argon2id hashes with the current profile
`m=19456 KiB`, `t=2`, `p=1`, a unique 16-byte cryptographic salt, and a 32-byte
derived key. The parameters travel with every hash so a successful verification
can identify a strictly weaker profile and request an atomic replacement.
Stronger or mixed future profiles are never replaced by an older running binary.
Generation profiles cannot fall below the current baseline.

Verification strictly parses and bounds stored Argon2id parameters before
allocating memory, derives the candidate, and compares it in constant time.
The accepted historical range is deliberately wider than the generation
profile so weaker older hashes can authenticate once and be upgraded, while
upper bounds prevent a corrupted database value from requesting unbounded CPU
or memory. Malformed hashes return safe errors that contain neither the hash nor
the submitted password.

Transitional bcrypt credentials are verification-only. Successful `$2a$`,
`$2b$`, and `$2y$` verification always returns `NeedsRehash`; callers must hash
the exact submitted value with the current Argon2id profile and replace the
credential in the same authenticated workflow. Bcrypt costs above the bounded
legacy range are rejected before the expensive comparison. New password policy
and compromised-password blocklist checks remain use-case concerns and are not
silently applied to legacy verification.

IDN-003 must enforce at most one active password credential per user and must
not copy credential hashes into audit or outbox payloads.

## Roles and permissions

Roles group permissions; users receive roles through `RoleAssignment`.
`RolePermission` is the explicit many-to-many grant between those catalogues.

Role and permission keys are lowercase and namespaced, for example
`academy.instructor` and `academy.course.manage`. Keys are stable machine
identifiers; names and descriptions may change. System roles are marked so
administrative use cases can prevent destructive edits.

Assignments may expire or be revoked and may identify the granting user. A
missing grantor represents a controlled bootstrap or migration, not an
anonymous administrative action. The database must prevent duplicate active
assignments for the same user and role.

`AuthorizationRepository` persists both catalogues, their grants, and user
assignments. Role and permission keys are immutable during updates, which use
optimistic timestamps; duplicate keys, grants, and unrevoked user-role
assignments produce typed conflict errors. Revocation is explicit: an expired
but unrevoked assignment remains a historical assignment and must be revoked
before the same role can be assigned again. Repository errors sanitize
PostgreSQL details before crossing the adapter boundary.

`AuthorizationService` evaluates permissions at server-controlled UTC time.
Evaluation requires an active user, an unrevoked assignment whose grant and
expiry window contains that time, and a role-permission grant that has already
taken effect. Missing users and unknown stable permission keys return typed
errors; inactive, expired, revoked, or unassigned users are ordinary denials.
The evaluator fails closed on every storage error. Privileged invitation
acceptance publishes the resulting role assignment atomically. Future direct
role and permission administration must likewise go through an application use
case that supplies actor context and publishes the catalogue change event; raw
repository calls are not an auditable administration API.

An active password credential with `must_change_at_next_login=true` suppresses
all platform permission grants. The authenticated user may reach the dedicated
password-change use case, but cannot exercise administrator or instructor
capabilities until the required replacement succeeds and a fresh session is
created.

## Student provisioning

ENR-005 assigns the stable `academy.student` role only to an existing active
Identity user after a fully paid Academy application event. Payment does not
verify an email address or reactivate a pending, suspended, or deactivated
identity. The public application journey must establish email ownership and an
active stable user before checkout.

Reversible migration `000011_identity_student_role` installs the fixed system
role so no environment depends on a manual database seed. Provisioning locks
the user, resolves that role by its stable key, and creates at most one
unrevoked user-role assignment. The assignment and
`identity.user.role_changed.v1` commit in one Identity transaction, with the
Billing event ID recorded as envelope causation. A replay returns the existing
assignment without another event. Inactive users fail closed and enter normal
worker retry/terminal-failure operations.

ENR-006 consumes the later enrollment-activation event only after the Platform
notification sender reports ready. For an active, email-verified learner who
has no password credential, it issues a dedicated first-password setup link.
The raw 256-bit token is handed directly to the notification port; PostgreSQL
retains only its SHA-256 digest and the outbox never contains the token or email
address. The setup link expires after 24 hours by default and completion
atomically consumes it while creating the first Argon2id credential. A learner
who already owns a credential receives enrollment confirmation without a
password action, so payment never replaces an existing password.

If provider delivery fails or has an unknown outcome, Identity atomically
revokes that attempt's token and publishes an identifier-only security record.
A worker retry issues a fresh token and uses a token-specific provider
idempotency key. This can produce more than one email after an ambiguous
provider outcome, but only the newest successfully delivered token remains
usable; avoiding that safe at-least-once tradeoff would require recoverable raw
secret escrow. ENR-005 therefore does not create an undeliverable raw setup
token while no notification handoff exists.

These permissions cover platform and product-level capabilities. Resource
authorization such as access to a particular cohort, submission, payment, or
lead remains with the owning business module.

## Sessions

A `SessionFamily` groups the rotation lineage created by one authentication
event. Revoking a family invalidates every session in that lineage. A `Session`
contains:

- user, family, and authenticating credential IDs;
- distinct 32-byte digests for the opaque session and CSRF secrets;
- active, superseded, or revoked state;
- idle and absolute expiry;
- last-seen and audit-safe client metadata; and
- mutually exclusive supersession or revocation metadata.

Raw secrets are never part of the model. A session is usable only while active,
after creation, and strictly before both expiry deadlines. Supersession names
the replacement session, while revocation records a bounded safe reason code.
An expired session does not require a conflicting stored status: expiry is
derived from its server-controlled deadlines.

`SessionSecret` and `CSRFSecret` each contain 256 random bits and use canonical
unpadded base64url only at the explicit client transport boundary. Their Go
formatters redact the value and JSON serialization fails. PostgreSQL receives
only SHA-256 digests; because the inputs are uniformly random high-entropy
secrets, password hashing is neither required nor appropriate for this lookup.

`SessionRepository` creates the family and initial session in one transaction
and refuses creation unless both the user and authenticating credential are
active. Verification fails closed unless the session, family, user, and
credential remain active and the server-side idle and absolute deadlines both
permit the request. A transaction-backed verification variant coalesces
last-seen writes while preserving the configured idle window and never
extending the absolute deadline.

Rotation preserves the original absolute deadline and atomically inserts the
replacement before superseding the old session. Mutations lock the family
before its session so rotation and revocation use one deadlock-resistant lock
order. A superseded secret presented to rotation is treated as replay: the
family and every still-active member are durably revoked before
`ErrSessionReplayDetected` is returned. Ordinary verification of the same stale
secret only returns the non-enumerating `ErrSessionNotUsable` result.

Current-session logout, family revocation, and user-wide revocation are
separate repository operations. Safe reason codes reach the use-case layer;
raw secrets never reach logs, metrics, traces, events, or repository errors.
Session rotation, logout, and suspicious refresh replay now publish validated
security audit records inside the same PostgreSQL transaction as the lineage
mutation. Successful replay recording is committed before
`ErrSessionReplayDetected` crosses the application boundary.

## Authentication application layer

`AuthenticationService` owns login, logout, refresh, authoritative session
verification, and current-user orchestration. It depends on the narrow
`AuthenticationStore` application port rather than SQL. The PostgreSQL adapter
composes the existing repositories and commits a successful password
verification timestamp, any bcrypt-to-Argon2id replacement, and the initial
session in one transaction. An optimistic credential version prevents a login
from racing a credential change.

All missing-user, missing-credential, inactive-user, and password-mismatch
outcomes return the same `ErrInvalidCredentials` result. Unknown identities
still perform one verification against a process-local dummy Argon2id hash to
avoid a fast-path timing oracle. Password verification and a required rehash
share one bounded concurrency slot. The production default permits four
simultaneous operations; because accepted stored profiles are capped at 64 MiB,
this bounds worst-case password-hash working memory to roughly 256 MiB per
process. The slot is released before database work and waiting respects request
cancellation. Distributed and account-aware attempt throttling remains a
Gateway and IDN-013 concern.

Refresh rotates the opaque secret and preserves the family's absolute expiry.
A superseded secret presented to refresh returns the machine-checkable replay
error after the repository revokes its family. Logout deliberately succeeds
for malformed, unknown, expired, or already-revoked secrets, while storage
failures remain distinguishable internally. Session verification and
current-user lookup map unusable durable state to `ErrInvalidSession` and never
fall back to cached authority.

## One-time secrets

`OneTimeSecret` supports invitation, password-reset, first-password setup, and
email-verification flows. It stores only a 32-byte digest and has active,
consumed, or revoked state. Consumption must occur before expiry and is
mutually exclusive with revocation.

Purpose and user binding prevent one flow from accepting a secret created for
another flow. Repositories must make consumption atomic so concurrent requests
cannot successfully use the same secret twice.

## Privileged invitations and first-login passwords

Administrators and instructors share one invitation mechanism. Only the fixed
`platform.admin` and `academy.instructor` roles are invitable, and each target
requires its own invitation permission. Public registration cannot select or
assign either role.

Issuance creates a pending user and a 256-bit opaque invitation token. The raw
token is returned exactly once for delivery; PostgreSQL receives only its
SHA-256 digest. The reversible `000003_identity_invitations` migration binds
the invitation-purpose secret to the exact role and inviter through a composite
foreign key. The role assignment is intentionally deferred until acceptance,
so a pending account has no privilege-bearing assignment.

Acceptance atomically consumes the unexpired token, activates and verifies the
invited email, creates the intended role assignment, and creates an Argon2id
password credential with `must_change_at_next_login=true`. Concurrent attempts
therefore produce one winner. Authorized inviters may revoke an unused token;
consumed, revoked, expired, malformed, and unknown tokens share the public
invalid-invitation outcome.

The first-login replacement verifies the current password, rejects reuse,
applies the 15-to-1024 Unicode-character policy and common compromised-value
blocklist, writes a fresh Argon2id hash, clears the forced-change flag, and
revokes every existing session in the same transaction. The user must then log
in again. The policy deliberately has no composition or periodic-rotation
rule. Email delivery, HTTP contracts, and business-context security events
remain with later owning tasks.

## Password reset and email verification

Password-reset and email-verification requests deliberately separate their
public accepted outcome from the internal delivery handoff. Unknown,
ineligible, and already-satisfied subjects produce no delivery but are not
reported as account lookup failures. HTTP handlers must preserve that
non-enumerating boundary when IDN-012 publishes the routes.

Both flows use the same canonical 256-bit one-time token and SHA-256
digest-only persistence as invitations. A replacement request locks the user,
revokes the previous active secret for that purpose, and stores the new secret
atomically. A partial unique index independently guarantees that multiple
Gateway instances cannot leave more than one active secret for a user and
purpose. Password-reset secrets expire after 30 minutes by default and cannot
be configured beyond 24 hours. Email-verification secrets default to 24 hours
and cannot exceed seven days.

The reversible `000004_identity_recovery` migration adds purpose-bound records
for both flows. A password reset records the exact active credential version
and normalized email that existed at issuance. An email verification records
the exact normalized address that received the message. Changing the password
or address therefore invalidates an outstanding link rather than applying it
to newer account state.

The reversible `000014_identity_password_setup` migration adds a separate
binding for passwordless paid learners. Setup is deliberately not recovery: it
is issued only when the active, verified user has no active password credential,
and completion creates rather than replaces a credential. Delivery failure
revokes the undisclosed token before a worker retry issues a fresh link.

Password-reset completion validates the shared Unicode-aware password policy,
performs a capacity-bounded Argon2id hash, atomically consumes the secret,
replaces the bound active credential, clears any first-login change flag, and
revokes every session. The old password and all old sessions are unusable; the
user must authenticate again with the replacement password. Concurrent
completion attempts have one winner.

Email-verification completion atomically consumes the secret and verifies only
the bound current address. A pending user becomes active, while an active user
remains active. A pending privileged-invitation user is excluded because
invitation acceptance owns both activation and email verification; a public
verification link cannot bypass its role- and credential-creation transaction.
Suspended, deactivated, already-verified, stale-address,
expired, revoked, consumed, wrong-purpose, malformed, and replayed secrets all
fail through the same public invalid-verification result. Delivery adapters,
HTTP/OpenAPI contracts, rate limiting, and business-context security telemetry
remain with IDN-012, notification work, the Gateway controls, and IDN-013.

## Passwordless applicant sessions

ENR-007 reuses email verification as proof of address before a first-time
prospective learner receives an application-only browser session. A returning
verified learner receives a separate, purpose-specific single-use access link,
so an expired browser session never forces a duplicate application or locks an
unpaid learner out. The request remains non-enumerating: it creates or reuses a
pending user, while suspended, deactivated, privileged-invitation, and
unknown-delivery states do not disclose account existence.

`auth.applicant_sessions` stores independent SHA-256 digests for a 256-bit
opaque cookie and CSRF secret. Raw values exist only in the confirmation
response and `Set-Cookie`. Sessions require an active, email-verified user,
expire after 24 hours, can be explicitly revoked, and authorize only the
Academy application boundary. They cannot authenticate `/v1/auth`, Identity
administration, course administration, instructor, or general account routes.
The normal durable Identity session remains an accepted alternative for an
existing signed-in user.

`auth.applicant_access_tokens` stores only digests of returning access links.
Issuing a new link revokes the previous unconsumed link, confirmation consumes
it atomically, and the link cannot change email-verification or account state.

## Persistence requirements for IDN-003

The first Identity migration must preserve these rules:

- UUID primary and foreign keys using the named model identities;
- `TIMESTAMPTZ` for every model timestamp;
- unique normalized user email;
- unique role and permission keys;
- unique role-permission pairs;
- no duplicate active user-role assignments;
- at most one active password credential per user;
- unique fixed-length session and one-time-secret digests;
- check constraints for every declared state, kind, algorithm, and purpose;
- check constraints for mutually exclusive terminal fields and ordered expiry;
- restrictive user deletion, with lifecycle state used instead of cascaded
  identity deletion; and
- indexes for login lookup, active role evaluation, session verification,
  session-family revocation, and one-time-secret verification and cleanup.

The migration may add storage-specific concurrency columns, but those fields do
not become part of the domain model unless they express a business invariant.

These requirements are implemented by the reversible embedded migration
`migrations/000002_identity_models`. Its real-PostgreSQL lifecycle test verifies
the complete apply, partial rollback, full rollback, and reapply sequence.
The role-bound invitation extension is implemented by the independently
reversible `migrations/000003_identity_invitations` migration and is covered by
the same lifecycle test. Credential- and address-bound recovery records plus
the active-secret uniqueness invariant are implemented by the reversible
`migrations/000004_identity_recovery` migration.

## PostgreSQL repositories

`UserRepository`, `CredentialRepository`, and `SessionRepository` map these
domain models to the `auth` schema. User and credential repositories accept the
shared `database.DBTX` contract, allowing the same adapter to run through the
connection pool or participate in a caller-owned transaction. Session
operations require the pool's transaction capability for atomic lineage
mutations and additionally expose transaction-scoped creation for composition
with login credential updates and outbox writes. The repositories provide
create, verification and lookup, lifecycle update, rotation, and revocation
operations. Hard deletion is intentionally absent; lifecycle states preserve
stable identities.

Every write validates the complete domain model before issuing SQL. Updates use
the previously read `updated_at` value as an optimistic concurrency token and
reject stale writes. PostgreSQL uniqueness and foreign-key failures are mapped
to stable Identity errors for duplicate email, duplicate active password
credential, duplicate IDs, and missing users.

Credential hashes and session digests are bound only at the database adapter
boundary. Repository errors never contain query arguments, and PostgreSQL
errors are reduced to a safe SQLSTATE-based failure so server diagnostics
cannot leak a hash, session secret, or login address. Use-case metrics and
structured logs belong above the adapter, where an operation has business
meaning and can be recorded without sensitive values.

## Security audit and telemetry

Identity persists `identity.security.recorded.v1` through the shared
transactional outbox. Successful authentication and state-changing operations
enqueue their audit record in the authoritative state transaction; rejected
login attempts enqueue a separate event with either the known stable user ID or
the fixed anonymous subject. The event model cannot represent submitted login
addresses, credentials, hashes, raw session/CSRF secrets, or one-time tokens.

The Gateway records matching structured security-operation logs with request
and trace correlation plus safe stable identifiers. Prometheus-compatible
`kybern_identity_security_operations_total` telemetry uses only the bounded
`identity_operation`, `identity_outcome`, and `identity_reason` labels. User,
session, IP, user-agent, and email values are deliberately excluded from metric
labels to prevent sensitive data exposure and unbounded cardinality. Telemetry
observation never changes an Identity use-case result. Public recovery requests
use the same `request_accepted` telemetry reason whether or not an eligible
subject exists, preserving the API's non-enumerating contract.

## Basic account profiles — P3-001

`auth.account_profiles` stores optional account first/last/display names by
stable Identity user ID. GET returns blank names/version zero when no row exists.
PUT requires all names (100/100/160 Unicode characters), trims surrounding
whitespace, rejects blank/control-containing names and uses an expected integer
version to prevent lost updates. GET/PUT require a regular active session;
mandatory password changes must be completed first. No elevated role is needed
to edit one's own names. The caller ID is always session-derived.

This is shared basic account metadata; application answers, published alumni
profiles and certificate names remain Academy records. Email, status, roles and
credentials cannot be changed through this endpoint. There is no automatic
application-name import or historical-name rewrite. Profile names do not enter
outbox events or logs. Once populated, migration 50 refuses a destructive down
without an explicit preservation plan.

## Additional role invitations

Administrator and instructor invitations reuse the normalized-email Identity account. Distinct unexpired role invitations may coexist, including before the first invitation is accepted. Issuance serializes on the normalized email and user row and rejects an existing role assignment or outstanding invitation for the same role. Suspended/deleted accounts are not invitable.

Pending users submit `password` and create their initial credential once. Active users submit `currentPassword`, which is verified against their existing credential; first-login password replacement must already be complete. Acceptance rechecks the credential inside the transaction, consumes the role-bound token once, and assigns only the invited role. It preserves other roles, credentials and account identity. Neither path bypasses inviter permissions or Workforce eligibility for administrative product operations. Workforce staff invitation behavior is unchanged.

Migration 54 retains exclusive recovery secrets while permitting role-scoped invitations. Its rollback refuses to recreate the exclusive index if multiple active invitations remain; finish or explicitly revoke those invitations before rollback.
