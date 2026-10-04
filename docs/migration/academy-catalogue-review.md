# Signed Academy catalogue preflight

This increment validates reviewed cohort and DevOps course configuration against
the pinned V1 cohort snapshot and an isolated V2 rehearsal database. It does not
import, adopt, publish, grant access, or approve curriculum. MIG-003 remains In
Progress; a successful preflight is not a completed Academy migration.

```text
import-v1 validate-academy-catalogue REVIEW.json SIGNATURE.base64
```

Supply `KYBERN_V1_DATABASE_URL`, `KYBERN_IMPORT_DATABASE_URL`, and the separately
trusted base64 Ed25519 public key in `KYBERN_IMPORT_REVIEW_KEY`. The detached
signature covers the exact review bytes. Follow the key custody and signing
procedure in [the import runner](import-runner.md). Do not commit reviews
containing real personal data or routing values. There is no apply command.

## Reviewed inputs

The JSON uses the shared configuration fields: `version` (1), `scope`
(`academy_catalogue`), `run_id`, `namespace`, `actor_id`, `source_commit`,
`migration_tree`, `source_database`, `target_database`, `cutover_at`, `expires_at`,
`source_rows`, `source_sha256`. Omit `batch_size` (only zero is accepted).
Use the pinned source metadata and checksum from
[cohort inspection](academy-cohort-inspection.md), not an invented snapshot.
Cutover must not be in the future and approval must remain unexpired. Only
rehearsal/test target database names are accepted; the ordinary application
database is refused.

`cohorts` must contain exactly one entry for every source cohort, with no missing,
extra, or duplicate canonical positive 32-bit source IDs:

- `source_id`, opaque `evidence_ref`, unique `code`, `description`, `capacity`.
- `applications_open_at`, `applications_close_at`, `starts_at`, `ends_at`,
  `status_changed_at`, and `completed_at` only for a completed cohort.
- `course`: `legacy_kind` must be `devops`; provide `code`, `name`, `description`,
  `tuition_amount_minor` (Kobo), `installments`, `lead_instructor_id`,
  `curriculum_author_id`, `default_class_minutes`, and `created_at`.
- `installments`: explicit `enabled` plus `initial_amount_minor`, `count`,
  `interval_days`, `grace_days`. Disabled terms require zero numeric values;
  enabled terms use the live Academy domain bounds.

Tuition must be explicit, including zero for an intentionally free course.
Missing tuition, installment configuration, or the enabled flag is not silently
interpreted as a free course or a payment policy. Capacity is 1–10,000; class
duration is 15–720 minutes. Existing Academy code/text, pricing and schedule
validation applies. Maximum review size is 2 MiB and 1,000 cohorts. Unknown,
duplicate/case-ambiguous fields and trailing JSON are rejected.

The source name is preserved after the agreed trim rule, and source creation
time is preserved. Reviewed course creation cannot precede cohort creation or
follow cutover. V1 `active` maps to active; `graduated` maps to completed.
`onboarding` maps to draft before application opening, accepting applications
from opening until closing, and applications closed at/after closing. Lifecycle
timestamps must agree with these boundaries; completed time must equal the
reviewed status-change time. Draft status-change time equals source creation.
Completion need not equal the planned end date. No missing dates are invented.

## Reference checks, not access approval

The actor must currently have `identity.legacy_import.apply`,
`academy.cohort.administer`, and `academy.course.administer`. Both course owner
UUIDs must reference users already imported through the Identity migration
receipt flow. This intentionally does not require historical owners to be
currently active or verified. It does **not** establish instructor permission,
employment, course access, or curriculum approval. The result explicitly says
`instructor_access_verified: false` and `curriculum_review_required: true`.

Cohort/course/proposed lead-reference IDs are deterministic, domain-separated
UUIDs derived from the reviewed namespace and source ID, independent of run ID.
The course is validated only as an in-memory draft configuration. No historical
assignment event, assigned-by actor, or published curriculum is fabricated.

## Read-only guarantees and output

Source inspection and candidate construction use the same repeatable-read,
read-only snapshot with pinned clean V1 schema version 32. The target transaction
is also repeatable-read/read-only, requires clean V2 schema 42, and checks actor
authorization and expiry. Existing cohort/course IDs or codes, proposed lead
assignment IDs, and legacy mapping reservations block rather than being adopted.
Any future apply step must revalidate these conditions; preflight is not a lock
or durable reservation.

Success reports `configuration_validated_read_only`, aggregate cohort/course
counts, and the count of source routing values still requiring archive review.
It never prints names, owner IDs, evidence references, or Telegram routing
values. `target_written` and `full_migration_complete` remain false. No receipt,
journal, event, grant, invitation, curriculum, or archive is written. Signature
or initial configuration errors exit 2; source-dependent model or source/target
validation failures exit 1;
successful preflight exits 0. No HTTP contract or SQL migration is added.

Tests exercise the actual compiled CLI against temporary PostgreSQL source and
target databases with database-enforced read-only connections, compare table
fingerprints, and cover repeated validation, invalid configuration, ownership
references, missing actor permission, source drift, wrong target and collisions.
The subsequent [curriculum review](academy-curriculum-review.md) validates new
migration-time approval and instructor assignments, not invented historical
events. Routing archive handling and actual catalogue persistence remain
separate work.
