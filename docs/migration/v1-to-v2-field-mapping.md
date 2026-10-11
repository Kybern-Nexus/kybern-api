# V1-to-V2 Field Mapping Contract

## Purpose

This contract defines how the Kybern V1 database is interpreted before any ETL
code is written. It prevents migration code from guessing at identity,
authorization, money, course ownership, lifecycle state, or data that has no V2
destination.

The canonical field inventory is
[`v1-schema-manifest.json`](v1-schema-manifest.json). The canonical mapping is
[`v1-to-v2-field-map.tsv`](v1-to-v2-field-map.tsv). The TSV contains one row for
every materialized V1 field and is validated by an automated Go test.

## Pinned source

- Repository: `https://github.com/ifeoluwashola/portfolio`
- Commit: `8bcdc5248d998eeca681d3adf424e8693ebc5c7b`
- Migration tree: `7963bd08d15a4603fd9a97c52ca65ae7fdfd3f30`
- Materialized migration version: `32`
- Materialized schema: PostgreSQL `public`, excluding the migration tool's
  `schema_migrations` bookkeeping table
- Inventory size: 30 tables and 243 fields

The V1 repository is an immutable migration source. No V1 file or database row
may be changed to make an import pass.

If V1 changes after the pinned commit, the schema must be materialized again,
the manifest commit and migration-tree IDs must be updated, and the exact field
coverage test must pass before MIG-003 may consume the new source.

## Mapping actions

| Action | Meaning |
|---|---|
| `map` | The source value is copied or normalized into an explicit V2 field. |
| `derive` | The source contributes to one or more V2 values or child records under a deterministic rule. |
| `reference` | The value resolves an entity through the legacy-ID map introduced by MIG-002. |
| `reconcile` | The value is evidence checked against an authoritative source or recomputed ledger; it is not blindly copied. |
| `archive` | The value has no safe operational V2 destination and is retained only in an access-controlled migration artifact. |
| `discard` | The value is obsolete security material and must not survive migration. |

An archive action is not an undocumented drop. Rehearsal reports must include
the row count, checksum, retention classification, and access policy for every
named archive. A discard action must include only counts, never the discarded
secret or digest.

The user approved **180-day**, encrypted, migration-administrator-only retention
for the Academy routing/transcript archive on 2026-09-24. See the
[local artifact contract](academy-restricted-archive.md) for exact deadlines,
key custody, cleanup and production-rollout prerequisites. This policy does not
implicitly authorize exporting other archive categories.

## Required reviewed migration input

ETL must refuse to start until a signed, versioned run configuration supplies:

1. A cutover timestamp, deterministic ID namespace, and one active V2 Identity
   user authorized as the migration actor.
2. For every V1 cohort: the V2 code, capacity, application window, start and end
   dates, description, status timestamps, and the one legacy DevOps course to
   create beneath it.
3. For every imported legacy course: code, name, description, tuition in Kobo,
   installment terms, lead instructor Identity user, curriculum author, and
   default class duration.
4. A reviewed principal map for V1 administrators and instructors. A V1 role
   name never proves employment, Workforce membership, or privileged access.
5. A reviewed Workforce roster with relationship kind, lifecycle state,
   business arms, effective dates, and source evidence. Workforce data is not
   inferred from V1 `users` or `students` rows.
6. A manifest of V1 MDX blog slugs and titles plus the V2 content-owner user.
7. Allow-listed V1 notification type and route mappings. Unknown notification
   types remain archived and never become misleading V2 notifications.
8. Paystack settlement/export evidence for provider references whenever it is
   available, plus an approved manual-payment evidence roster for genuinely
   manual settlements.
9. Media metadata required by V2: object key, filename, content type, byte size,
   and SHA-256. A URL or V1 object key alone is not enough to create a V2 media
   row.

These inputs are configuration and review evidence, not hard-coded assumptions
inside ETL binaries.

## Global transformation rules

### IDs and replay

- Every migrated entity receives a V2 UUID generated once and persisted through
  the MIG-002 legacy-ID map. A source UUID is not silently reused.
- Deterministic synthetic records use a domain-separated namespace containing
  source system, entity type, and legacy ID.
- Several legacy rows may alias one V2 row after approved de-duplication, but a
  legacy row may never silently point at two V2 rows of the same entity type.
- Re-running a completed step must resolve the same target IDs and make no
  duplicate records.
- The concrete registry schema, conflict behavior, immutability rules, and
  privacy constraints are defined in
  [Legacy-ID mapping storage](legacy-id-mappings.md).

### Text, timestamps, URLs, and JSON

- Trim text but never silently truncate. A value outside V2 bounds is
  quarantined with its source identity and a non-sensitive reason code.
- Preserve a source timestamp when present. When V2 structurally requires a
  timestamp V1 did not record, use an explicitly documented related timestamp
  or the cutover timestamp and increment a `timestamp_fallback` discrepancy.
- Optional invalid URLs become empty only where the field map says so. Required
  invalid URLs quarantine the parent record. Accepted web URLs are HTTPS,
  contain no embedded credentials, and contain no fragments when V2 forbids
  them.
- JSON arrays retain source order. Invalid child entries are quarantined
  independently when the parent can remain valid.

### Identity and credentials

- Emails are trimmed and normalized exactly as V2 Identity does. Malformed
  emails and unreviewed normalized-email collisions are quarantined.
- A V1 `users` row and `students` row with the same normalized email are not
  automatically assumed to be the same person. A reviewed resolution must
  approve the merge and select a credential or require password setup.
- Valid bcrypt hashes migrate as bcrypt credentials and are upgraded to
  Argon2id after successful login. Unknown hash formats do not migrate.
- A V1 account is treated as email-verified only when a successful payment or
  reviewed principal record proves address control. Other users restart email
  verification in V2; account existence alone is not proof.
- Refresh tokens, revoked-token hashes, password-reset tokens, and email
  verification tokens are never migrated. Every browser signs in again and any
  pending recovery or email change restarts in V2.
- Academy suspension or disqualification does not disable the shared Identity
  user.

### Applications and enrollments

Applications are de-duplicated by normalized email and mapped course. Priority
is: reconciled paid application, reconciled paid waitlist deposit, existing
student, latest submitted application, then unpaid waitlist entry. Lower-priority
duplicates remain in the archive and alias the reviewed canonical application
through MIG-002.

- A paid V1 application must match `payment_history` or approved provider
  evidence before it becomes `seat_confirmed` and creates an enrollment.
- An old Pending application becomes `expired`. Only an explicitly verified
  live payment window remains `payment_pending`.
- A V1 student without an application can receive a synthetic `seat_confirmed`
  application only through independently reconciled financial evidence and
  reviewed enrollment lifecycle. A student row takes precedence over an unpaid
  form but is not payment proof. No historical checkout reservation or payment
  event is fabricated. Missing profile fields remain empty.
- An unpaid waitlist row becomes a resumable draft in the reviewed destination
  course. Its `updated_at` may be refreshed at cutover only when Kybern sends a
  resume notice, giving the applicant the normal cleanup window.
- A waitlist row with a reconciled deposit becomes `seat_confirmed`, creates an
  active enrollment, and creates the corresponding partial billing state.

### Money

- All V1 monetary integers are Kobo and map to V2 NGN minor units without
  multiplication or division.
- `payment_history` and reconciled `waitlist_transactions` are ledger evidence.
  Mutable totals in `student_billing` and `waitlist` are checks, not truth.
- Every successful legacy transaction produces one V2 transaction, allocation,
  and receipt. The Paystack reference remains the provider reference. Because
  V1 did not persist Paystack transaction ID or channel, ETL uses an explicit
  domain-prefixed legacy surrogate and `legacy_import` channel unless provider
  export evidence supplies the original values.
- Imported allocations may not exceed the reviewed course tuition. Missing
  payments, duplicate references, aggregate mismatches, overpayments, or
  currency ambiguity are financial blockers, not warning-only conditions.

## Lifecycle value maps

| V1 source | V2 result |
|---|---|
| Cohort `onboarding` | derive `draft`, `accepting_applications`, or `applications_closed` from reviewed schedule and cutover time |
| Cohort `active` | `active` |
| Cohort `graduated` | `completed` |
| Application `Paid` | `seat_confirmed`, only after payment reconciliation |
| Application `Pending` | `expired`, unless a live payment window is verified |
| Student `active` | active enrollment |
| Student `disqualified` | disqualified enrollment; Identity remains active |
| Student manual lock | suspended enrollment with migration provenance; not a payment lock |
| Billing `paid_in_full` | paid payment and completed installment plan when one exists |
| Billing `good_standing` | pending or partially paid obligation with no lock |
| Billing `payment_locked` | partially paid obligation plus a lock on a concrete overdue installment |
| Assignment `pending`, `passed`, `failed` | same submission state; terminal states create an immutable grade |
| Lab `active` | `published` |
| Lab `solved` or `archived` | `archived` |
| Capstone `pending` | `submitted` |
| Capstone `needs_revision` | `changes_requested` plus review |
| Capstone `approved` | `approved` plus review and graduation |

Unknown lifecycle values are quarantined. ETL must not choose the nearest value.

Each V1 cohort receives one configured legacy DevOps course. The course has the
reviewed lead instructor assignment and one approved curriculum version built
from that cohort's V1 weeks. It is published while the cohort is onboarding or
active and archived when the cohort is completed. This course is a real V2
record, not a permanent global course shared by future cohorts.

V1 has no curriculum approval or instructor-assignment audit history. The
approved migration policy is to obtain new, explicit migration-time administrator
approval and instructor assignments, preserving original week/material timestamps.
Do not use historical course dates or the generic timestamp-fallback rule to
fabricate these new decisions. Current instructor eligibility and administrator
authority must be checked; the author cannot approve their own curriculum.
See [migration-time curriculum approval](academy-curriculum-review.md).

## Deliberate non-operational imports

Completed assignment policy, approved 2026-09-25: preserve original definitions,
submissions and results as read-only legacy history with separate migration
provenance, not newly authored operational assignments or grades. Original scores
and outcomes are not recalculated; historical attribution is not invented.
Missing/conflicting evidence blocks review. The assignment rows in the field map
describe the earlier operational destination and are superseded for **completed
work** by [this policy](academy-assignment-history-review.md). Ongoing work,
durable history storage, enrollment and media reconciliation remain separate
work; signed validation alone authorizes no import.

The current V2 schema has no first-class operational destination for the
following V1 data:

- general learner avatar, biography, and username;
- peer comments on Break-It Lab submissions;
- free-form historical notification message text;
- Telegram routing state;
- presentation-only project color classes; and
- the old audit table.

These values are explicitly archived, not silently deleted or repurposed. If
Kybern decides that learner profiles or lab peer comments must remain live
features, a dedicated V2 model and migration task must be approved before
MIG-003. Private learner data must never be copied into public alumni records as
a workaround.

## Import order

The [scoped rehearsal runner](import-runner.md) implements the independent
Consulting contacts adapter and [reviewed Identity users/selected credentials](identity-principal-import.md).
Signed configuration binds the actor, source fingerprint, namespace, cutover
timestamp and rehearsal target; Identity also requires explicit principal,
credential and address-control decisions. A separate [role importer](identity-role-import.md)
handles explicitly approved administrators/instructors; student roles still await
enrollment processing. Setup and verification delivery remain unfinished.
Cohort, Workforce, billing, content
and media review inputs become mandatory with their adapters. These isolated
stages do not satisfy the full-import order or prove those domains are ready.
Full migration is deliberately unsupported today.

The dependency-safe order is:

1. reviewed migration actor, principal map, Workforce roster, and content owner;
2. Identity users, credentials, and approved role assignments;
3. cohorts, configured courses, instructor assignments, curriculum versions,
   weeks, materials, and synthesized assignment definitions;
4. canonical applications, application profiles, reservations, and enrollments;
5. payment obligations, transactions, allocations, receipts, installment plans,
   installments, and payment locks;
6. sessions, recordings, attendance, assignment submissions, labs and lab
   submissions, discussions, discipline, capstones, graduations, alumni, and
   notifications;
7. public profile, projects, blog post registry, metrics, comments, and likes;
8. consulting leads; and
9. restricted archives and media manifests.

Each stage writes reconciliation output and may be resumed only after all prior
stage blockers are resolved.

## Verification and observability contract

MIG-003 and rehearsal tasks must report, per entity type:

- extracted, mapped, inserted, aliased, archived, discarded, quarantined, and
  replayed counts;
- source and target checksums where stable ordering is possible;
- orphan and relationship failures;
- status translation and timestamp-fallback counts;
- financial totals by provider reference and by learner; and
- media manifest resolution counts.

Logs and metrics contain run ID, entity type, phase, result, and bounded reason
codes. They must never include names, emails, phone numbers, message bodies,
password hashes, tokens, Paystack secrets, or raw archived payloads.

MIG-001 changes no runtime HTTP API and adds no database table. Its executable
control is the exact-coverage test: the pinned manifest and field map must agree
on all 30 tables and 243 fields.
