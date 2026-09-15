# Academy cohort source inspection

Before constructing the signed Academy migration configuration, inspect the
trusted, pinned V1 snapshot:

```text
import-v1 inspect-academy-cohorts CUTOVER_RFC3339
```

Provide `KYBERN_V1_DATABASE_URL` through the environment. The timestamp must be
explicit, valid RFC3339 (fractional seconds allowed), nonzero, and not in the
future. No review key or V2 connection is used: this command observes input,
not approval to mutate it. The source transaction is repeatable-read/read-only;
the pinned version-32 schema inventory and clean migration state are checked.

## Output

The aggregate report includes the source database name, pinned commit/migration
tree, source row count and a SHA-256 snapshot checksum. Counts distinguish V1
`onboarding`, `active`, `graduated`, and unknown statuses. Invalid source IDs,
duplicate IDs, invalid cohort names and absent/future creation dates produce
bounded reason counters. A row with several failures counts once in
`invalid_cohorts`; reason counts may overlap. Duplicate-ID reasons count repeated
occurrences after the first; the whole source needs review if any are present.

V1 IDs must be canonical positive 32-bit integers. Names use the same trimmed
name bounds as the live Academy domain; values are not truncated. The original
untrimmed input is retained in the source checksum, not silently normalized away.
Raw statuses are not case-folded or guessed. For later transformation, onboarding
requires reviewed schedule/cutover rules, active maps to active, and graduated to
completed, as specified by the field-mapping contract.

No source IDs, names, Telegram routing values, users, passwords, enrollments,
payments or sessions appear in the output. The checksum covers all five cohort
fields in deterministic order, with UTC-normalized timestamps. It is evidence
for later snapshot comparison, not proof of source authenticity or approval.
It does not describe curriculum, students, or the entire Academy dataset.

The routing counter counts non-null `telegram_chat_id` rows, including empty
values. Those values require a restricted archive/operator decision; the
checksum includes them, but this command neither emits nor archives them.
`archive_materialized`, `target_written`, and `full_migration_complete` remain
false. Even an empty or structurally valid source reports `review_required`.

## Bounds and failures

The inspection accepts at most 10,000 cohorts and refuses unexpectedly large
individual text fields over 4,096 bytes before fetching their contents. The
normal V1 schema has tighter storage bounds; this additional guard protects
schema-compatible fixtures with altered types. Unknown statuses and ordinary
invalid input are reported for review. Schema drift, dirty migration state,
unreadable rows, excess rows or oversized fields fail without a partial report.
Invalid invocation/cutover exits 2; source/dependency failure exits 1. A successful
inspection exits 0 even when its report identifies invalid rows; that is not
permission to import those rows.

## Next reviewed inputs

The next Academy catalogue review must bind this source checksum and supply,
for every V1 cohort, its V2 code, capacity, description, application window,
start/end dates, lifecycle timestamps and the legacy DevOps course beneath it.
Each course additionally needs reviewed code/name/description, tuition in Kobo,
installment terms, lead instructor, curriculum author and class duration.
These values are absent from V1 or need business approval; this tool does not
invent them or treat instructor/admin role labels as ownership evidence.
No Academy persistence, enrollment-derived student roles or Billing migration is
implemented by this inspection increment. MIG-003 remains In Progress.

## Verification

Tests invoke the actual CLI against an isolated PostgreSQL source with a
database-enforced read-only connection and an unusable target URL. They cover
stable checksums, routing-input drift without disclosure, status/reason counters,
source immutability, dirty schema, unexpected columns, empty sources and limits.
Unit tests cover missing fields, duplicate/noncanonical IDs, name bounds and
future timestamps. No schema migration or HTTP endpoint is added.
