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
login address and account status; product profiles remain in their owning
modules.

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

## One-time secrets

`OneTimeSecret` supports invitation, password-reset, and email-verification
flows. It stores only a 32-byte digest and has active, consumed, or revoked
state. Consumption must occur before expiry and is mutually exclusive with
revocation.

Purpose and user binding prevent one flow from accepting a secret created for
another flow. Repositories must make consumption atomic so concurrent requests
cannot successfully use the same secret twice.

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
