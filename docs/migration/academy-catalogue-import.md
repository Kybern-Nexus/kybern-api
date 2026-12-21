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

For source routing IDs or transcripts, use **version 4** instead of 3 and add
`archive: {"run_id":"<archive UUID>","sha256":"<ciphertext SHA-256>"}` before
obtaining the new signature. All other values must still match the recorded
version-2 approval. Versions 1–3 reject an archive proof field. A version-4
review without proof fails; merely setting archive environment variables never
upgrades a version-3 review. See [archive proof](#archive-proof).

Separately signed **version 5** requires archive v2 and an explicit
`deferred_history_policy` to preserve pending week history before catalogue
mapping. It does not import that history into operational sessions or assignments.
See [history preservation](academy-history-preservation.md) for exact policy fields
and the still-outstanding native migration work. V3/v4 behavior remains unchanged.

Use the existing `KYBERN_V1_DATABASE_URL`, `KYBERN_IMPORT_DATABASE_URL`, and
`KYBERN_IMPORT_REVIEW_KEY` environment variables. The target must be an isolated
`kybern_rehearsal_*` or `kybern_test_*` database at tracked schema **55**, clean.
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

**Recording, assignment-instruction and assignment-due-date obligations still
block versions 3/4 before writes.** Version 3 also blocks routing/transcript
obligations; version 4 requires archive v1 proof for them. Version 5 requires
explicit archive v2 preservation and reports all native-history obligations as
still pending. Do not strip source fields to bypass old-version blockers or
mistake temporary preservation for native learning-history completion.

## Archive proof

First export and retain the [restricted archive](academy-restricted-archive.md).
Sign its exact ciphertext checksum and run ID into the version-4 apply review.
Supply `KYBERN_IMPORT_ARCHIVE_DIR` and `KYBERN_IMPORT_ARCHIVE_KEY` with the same
private directory/key custody controls used for export. The existing trusted
`KYBERN_IMPORT_REVIEW_KEY` must verify both the catalogue and archive reviews.

Import decrypts the exact file, verifies the embedded signature and fixed
180-day policy, and compares **every archived field, source ID, parent ID and
value** with the already hashed source rows, including Unicode, newlines and
empty strings. Matching counts alone are insufficient. Omitted, additional or
substituted records fail even if correctly re-encrypted with a new checksum.
The archive must match actor, namespace, source revision/tree, source and target
database names, cutover and both snapshot counts/checksums. Its run ID can differ
from the catalogue run ID. Archive expiry is not extended by import or replay.

Export-review authority is checked at archive creation; current retention is
checked at import time. Import separately requires its current, unexpired apply
review and recorded approval. An expired export review does not invalidate a
still-retained archive. Unlike offline purge, consumption requires the current
source pin. Missing files, wrong keys/checksums, untrusted signatures, unsafe
permissions and expired archives block both initial import and completed replay.

Proof is checked before opening the target, again under authorization locks, and
again before transaction completion. The journal binds the signed proof through
the version-4 apply digest; version-3 digest/replay compatibility is unchanged.
No plaintext archive contents enter operational tables or the journal. No new
schema is needed. Keep exact signed artifacts under existing operator custody.

The filesystem and PostgreSQL are **not one distributed transaction**. A proof
check establishes availability at verification time, not a permanent storage
lease or a guarantee against later privileged deletion. Do not run file cleanup
or replacement concurrently with import. Supervised retention, protected storage,
key custody and backup expiry remain rollout requirements. Expiry/purge after
commit does not remove imported catalogue data, but it prevents this exact replay;
a later reconciliation workflow must not recreate archives to reset retention.

Successful v4 import/replay reports `archive_proof_verified=true`. Routing and
transcript counters remain source counts, not unresolved obligations in that
successful result. Errors never claim proof success. This proves preservation
only for routing IDs and transcripts, not recordings, assignments or full V1.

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

Archive-proof verification on 2026-09-24 also passed `make check`, the full
race-enabled PostgreSQL/Redis integration suite, and reversible migration tests.
The compiled CLI lifecycle now runs both without archives (v3) and with explicit
proof (v4) in CI and actual-V1-SQL fixture modes. Missing files/keys, mismatched
checksums, re-encrypted substituted transcripts, source drift and unsupported
recording/assignment/due-date obligations fail before any partial target writes.
Both variants test injected rollback, concurrent import/replay and preservation
of operational changes. Focused proof tests additionally cover metadata binding,
wrong signing/encryption keys, omitted/extra/duplicate records, exact retention
expiry, and still-retained archives after export-review expiry. Only synthetic
archive data was used; no actual operational V1 source was migrated.
