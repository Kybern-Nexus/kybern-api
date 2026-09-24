# Atomic Academy catalogue import

```text
import-v1 apply-academy-catalogue REVIEW.json SIGNATURE.base64
```

This imports cohorts, their configured legacy DevOps courses, lead instructors,
an assistant when the curriculum author differs, approved curriculum versions,
weeks and ordered HTTPS material links. It is a **rehearsal-only** MIG-003 stage,
not completion of the migration or permission for production cutover.

## Explicit authorization

First use `record-academy-approval` with the separately signed top-level version-2
[review](academy-approval-records.md). Then change **only** its top-level version
to **3**, obtain a new signature from the same trusted key, and run this command.
Nested catalogue version stays 1. All other values, including run ID, expiry,
approval time, source digests, ownership, schedules and pricing, must match the
recorded review. Versions 1 and 2 cannot invoke this write path. No old signature
is implicitly upgraded to an instructor-access grant.

Use the existing `KYBERN_V1_DATABASE_URL`, `KYBERN_IMPORT_DATABASE_URL`, and
`KYBERN_IMPORT_REVIEW_KEY` environment variables. The target must be an isolated
`kybern_rehearsal_*` or `kybern_test_*` database at tracked schema **39**, clean.
This increment introduces no tables or untracked DDL. It uses the existing
Academy schema, immutable approval ledger, legacy ID registry and import journal.

The actor requires all five current permissions: `identity.legacy_import.apply`,
`academy.cohort.administer`, `academy.course.administer`,
`academy.curriculum.review`, and `academy.legacy_approval.record`. Initial writes
also require imported, active, email-verified owners with
`academy.curriculum.manage`. The reviewer cannot be the curriculum author.
No roles, credentials, invitations, emails or historical business events are
created. New instructor assignments **do grant course-scoped instructor access**.

## Data, timestamps and blockers

The source must be an immutable reviewed snapshot. Cohort and curriculum reads
each use repeatable-read/read-only transactions. Candidate rows come directly
from those hashed reads, not later re-queries. Both exact signed digests must
match before any target write.

Original cohort creation, week creation/update and material-derived timestamps
are preserved. Null week creation uses parent cohort creation; null week update
uses effective week creation, as defined in the mapping contract. The synthetic
curriculum version, approval, publication and assignments use the **new reviewed
migration approval time**, never fabricated V1 approval history. Graduated
cohorts receive archived courses at that same migration-time decision; other
supported cohort states receive published courses. Existing reviewed cohort
schedule/state dates remain unchanged.

**Any routing archive, transcript archive, recording, assignment-instruction or
assignment-due-date obligation blocks this adapter before writes.** Those need
their corresponding preservation/mapping adapters; do not delete or strip source
fields to bypass the blocker. The aggregate report identifies outstanding row
counts. This restriction means the command is not yet suitable for an arbitrary
full V1 dataset, even when its catalogue content is otherwise valid.

## Atomicity and replay

All domain rows, legacy mappings and completion/checkpoint records commit in one
transaction. Failure at any point rolls back the entire stage; the earlier
approval record remains. Existing rows or mappings are never adopted without a
matching completed journal. IDs are deterministic within the signed namespace.
The immutable journal binds the exact signed apply bytes to the recorded run.

Identity authorization is held stable with SHARE table locks. Academy catalogue
tables use SHARE ROW EXCLUSIVE locks to serialize imports and prevent concurrent
administration from racing the checks. Lock waits are bounded to 3 seconds,
statements to 20 seconds, and the write phase to 30 seconds. Run in an isolated
maintenance rehearsal, not alongside live administration. Very large candidates
may hit the bound and safely roll back; this is not an unbounded bulk loader.

Successful initial application reports `catalogue_imported`. Exact replay reports
`catalogue_replayed`, `target_written=false`, `instructor_access_granted=false`.
Replay checks the receipt, mappings and graph identities, not mutable live values:
later course edits, instructor revocations/replacements and account suspensions
remain untouched. Current actor authority, unexpired review and matching source
are still required; current instructor eligibility is required only for new
grants. Missing provenance/graph rows fail rather than being recreated.

Keep the exact reviewed artifacts for replay. Changing expiry, key, formatting
or intent under the completed run does not renew it. Do not invent a new run to
adopt existing catalogue rows; expired replay authorization requires a separately
designed reconciliation/renewal workflow. Privileged DBA tampering with audit
tables is outside these application safeguards.

No HTTP contract changes. Operational output contains aggregate counts and safe
error categories, not curriculum text, credentials, source rows or owner IDs.
`full_migration_complete` remains false and issue #71 remains In Progress.

## Verification

`TestAcademyCatalogueImportCommandAgainstPostgreSQL` builds and executes the real
CLI against isolated PostgreSQL databases. It exercises active and graduated
cohorts, distinct/same lead-author cases, historical timestamp fallback, signed
approval binding, unauthorized versions, suspended owners, source drift,
unsupported content, injected rollback, concurrent processes and replay after
operational edits/revocation. Set `KYBERN_V1_TEST_MIGRATIONS_DIR` to the pinned V1
migration directory to construct a source from the actual read-only V1 SQL.

Local verification on 2026-09-24 passed `make check`, `make test-migrations`, and
the full race-enabled `make test-integration` with actual V1 source migration
tree `7963bd08d15a4603fd9a97c52ca65ae7fdfd3f30`. The normal local target stayed
at schema 39 with dirty=false and zero approval rows; no temporary test databases
remained. V1 was unchanged. GitHub publication and exact-head CI evidence are
tracked on issue #71; a local test result is not production migration completion.
The compiled CLI test also passes with CI's generic source fixture (text IDs).
Its test setup uses typed-compatible quoted ID predicates, so both that fixture
and the actual V1 integer-ID schema exercise the same assertions.
