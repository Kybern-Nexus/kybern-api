# Reviewed Workforce roster preflight

`import-v1 validate-workforce-roster ROSTER.json SIGNATURE.base64` validates an
explicit external roster against a migrated rehearsal database. This increment
is **read-only**. It does not provision staff, reserve identifiers, grant roles,
send invitations, enqueue events, or complete MIG-003. The separate
[version-2 apply command](workforce-roster-import.md) now imports reviewed staff;
an existing version-1 signature never authorizes writes.

## Why an explicit roster

V1 administrator/instructor labels are not evidence of employment or contracting.
An authorized Kybern reviewer must supply each person's retained imported Identity
UUID, employee/contractor relationship, lifecycle dates, and business arms. Keep
the evidence itself in a restricted review system; `evidence_ref` is a bounded
opaque reference, not an email, contract, URL with secrets, or document body.
The signature proves approval by the configured key, not the truth of evidence;
the reviewer remains responsible for checking it.

Only users with an Identity legacy-import receipt are supported in this migration
format. Newly hired external staff use the normal invitation workflow. Complete
the Identity import and readiness review first. Active roster members require a
currently active, email-verified Identity account. Other Workforce lifecycle states
may reference inactive accounts; validation never changes their Identity status.
No password, email-delivery, or product-access claim follows from a successful check.

## Version 1 contract

The top-level fields are `version` (1), `scope` (`workforce_roster`), `run_id`,
`namespace`, `actor_id`, `target_database`, `cutover_at`, `expires_at`, and `members`.
All UUIDs must be canonical and nonzero. Cutover must not be in the future and
approval must not have expired. The exact JSON bytes must have an Ed25519 signature
in the base64 signature file; the trusted public key is provided separately in
`KYBERN_IMPORT_REVIEW_KEY`. Maximum document size is 2 MiB and 1,000 members.
Unknown, duplicate, mixed-case, or trailing JSON fields/documents are rejected.

Each member supplies `user_id`, `evidence_ref`, `relationship`, `status`,
`created_at`, `status_changed_at`, optional `activated_at`, `suspended_at`,
`ended_at`, and `arms`. Existing Workforce domain lifecycle validation applies.
Creation and actual lifecycle timestamps cannot be later than cutover.
Each arm supplies `arm`, `created_at`, `starts_at`, optional `scheduled_ends_at`
and `ended_at`. Scheduled windows may extend into the future; actual end dates
must not. Arms cannot predate the relationship. Ended members must have all arms
explicitly ended no later than offboarding, including cancelled future arms.

This first format deliberately supports only one relationship per user and one
interval per business arm (Academy, Consulting, Contracting, Staffing). Duplicate
users or arms are rejected, not merged. Multiple employment spells or repeated
arm intervals require a later reviewed format; do not flatten historical records
to make this one pass. A member may have no arm yet.

Member UUIDs derive deterministically from namespace + user UUID; arm UUIDs from
namespace + member UUID + arm. Run-ID/expiry renewal does not change these IDs.
The proposed snapshots use version 1 and cutover as their `updated_at`; they are
not a reconstruction of every historical lifecycle event.

## Execution and safety

Set `KYBERN_IMPORT_DATABASE_URL` to an isolated `kybern_rehearsal_*` or
`kybern_test_*` database with schema 39, clean. No V1 connection is used by this
command. It opens a repeatable-read, read-only transaction and requires all of:

- `identity.legacy_import.apply`
- `workforce.member.manage`
- `workforce.arm_membership.manage`

These permissions are evaluated for the signed actor using Identity authorization.
They are not granted by this tool. Use the approved migration operator/key workflow.
Version 2 additionally requires `workforce.legacy_import.apply` and validates
exact receipt-backed replay. Version 1 still rejects
any existing Workforce relationship for the subject, even ended, or collision
with the proposed member ID blocks the roster. Existing records are never adopted.

Success reports `validated_read_only`, aggregate member/arm counts,
`records_written: 0`, `access_granted: false`, and `full_migration_complete: false`.
Failure reports `blocked` and sanitized errors, not roster fields. Exit 2 means
invalid invocation/signature/configuration; exit 1 means operational/preflight
failure. Preflight is a point-in-time observation: persistence must recheck all
conditions. The separate version-2 apply implementation supplies immutable
receipts, replay handling, and transactional writes. CMP/client/project access
stays outside this scope.

## Verification

The integration test builds and invokes the actual CLI with signed files and a
PostgreSQL-enforced read-only connection after a real Identity import. It checks
repeatability, aggregate-only output, missing provenance, inactive account denial,
suspended staff preservation, permission denial, target mismatch, and existing
relationship conflicts. Database fingerprints verify no account, role, mapping,
Workforce, or outbox mutations. Unit tests cover signed contract and lifecycle
validation. No real staff roster or production database is used.
