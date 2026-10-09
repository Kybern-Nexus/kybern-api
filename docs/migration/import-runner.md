# V1 import runner — scoped MIG-003 increments

`cmd/import-v1` implements one complete rehearsal path: `public.contacts` in
V1 becomes `consulting.leads` in V2, with durable legacy-ID mappings. MIG-003
remains **IN PROGRESS**. Remaining Identity workflows, Academy, Billing, Content, Workforce roster,
archive, and media adapters are not implemented by this increment. There is
no `all` or production-cutover command. Every runtime report includes
`full_migration_complete: false`.

A separate [Identity principal-review preflight](identity-principal-review.md)
now provides `inspect-identity` and signed `validate-identity` commands. These
are read-only prerequisites. The separately approved version-2
[Identity principal importer](identity-principal-import.md) now persists users,
selected credentials and approved aliases, with durable resume and safe replay.
That command does not import roles or send verification/password-setup messages.
A separately approved [Identity roles stage](identity-role-import.md) imports
only reviewed administrator/instructor assignments, with distinct authority and
revocation-safe replay. No V1 role label is treated as authorization evidence.
A [read-only Identity readiness audit](identity-readiness.md) now checks completed
principal runs and reports current account-state counts. It does not send email,
attempt login, evaluate product access, or approve a full migration.

## Operator workflow

1. Obtain a trusted, access-controlled V1 snapshot at the pinned MIG-001
   revision. Use a PostgreSQL account with read-only access to that snapshot.
2. Create an isolated V2 rehearsal database, apply the tracked V2 migrations,
   and provision the reviewed active Identity actor through the normal
   onboarding/authorization process. The actor needs `consulting.lead.manage`
   and must not have a mandatory password change pending.
3. Set `KYBERN_V1_DATABASE_URL` and run `go run ./cmd/import-v1 inspect`.
   Save its count and SHA-256 in the reviewed configuration. Inspect reads
   only schema metadata and contacts; it never reads passwords or tokens.
4. Review the configuration below. Have the designated reviewer sign its
   **exact file bytes** with Ed25519. Store the detached 64-byte signature as
   standard base64 in a separate file. Supply the trusted 32-byte Ed25519
   public key as standard base64 through `KYBERN_IMPORT_REVIEW_KEY`, managed
   separately from the configuration. Keep the private key with the reviewer;
   the importer does not receive or generate signing keys.
5. Set `KYBERN_IMPORT_DATABASE_URL` to the migrated rehearsal target. Run
   `go run ./cmd/import-v1 validate reviewed.json reviewed.sig`.
6. Run `go run ./cmd/import-v1 apply reviewed.json reviewed.sig`, retain the
   signed configuration and JSON report as restricted run evidence, and
   inspect the imported leads. Repeating `apply` verifies existing intake and
   reports replays without creating duplicates.

The following is a template, **not a runnable or signed configuration**. Replace
the illustrative IDs, dates, database names, count, and checksum before review.
Cutover time bounds imported timestamps; expiry bounds use of the approval.

```json
{
  "version": 1,
  "scope": "consulting_contacts",
  "run_id": "11111111-1111-4111-8111-111111111111",
  "namespace": "22222222-2222-4222-8222-222222222222",
  "actor_id": "33333333-3333-4333-8333-333333333333",
  "source_commit": "8bcdc5248d998eeca681d3adf424e8693ebc5c7b",
  "migration_tree": "7963bd08d15a4603fd9a97c52ca65ae7fdfd3f30",
  "source_database": "kybern_rehearsal_v1",
  "target_database": "kybern_rehearsal_v2",
  "cutover_at": "2026-09-08T12:00:00Z",
  "expires_at": "2026-09-08T14:00:00Z",
  "source_rows": 0,
  "source_sha256": "REPLACE_WITH_INSPECT_OUTPUT"
}
```

Only target names beginning `kybern_rehearsal_` or the integration harness's
`kybern_test_` are accepted, and source and target names must differ. V2 must
be clean at schema version 43; later schema changes must explicitly revalidate
the adapter. The ordinary `kybern_v2` development database is not an import
target. Database names are an operator guard, not a replacement for database
permissions and trusted connection configuration. Source metadata and hashes
cannot independently prove that a server contains authentic V1 data.

`validate` checks the signature, expiry, embedded 30-table/243-field inventory,
clean V1 version 32, contact count/digest, every contact transformation, target
version/name, and actor authorization. Its target transaction is read-only.
It does not simulate destination inserts or detect every target conflict;
`apply` checks those atomically under the target database's constraints.

## Transformation and transaction behavior

- All eight V1 contact fields are read explicitly. Names, email, company,
  role, and message use the same validation as the live Consulting API.
  Optional null company/role become empty strings. Values are never truncated.
- Email spelling is retained after trimming, and normalized email is lowercase.
  Contact `role` is descriptive context and grants no Identity permissions.
- The source creation timestamp becomes both V2 submission and initial update
  time. Missing or post-cutover timestamps block the entire stage.
- UUIDv5 candidates use the reviewed namespace and the domain-separated name
  `kybern-v1/contacts/consulting.leads/v1` followed by a NUL and the source ID.
  Every candidate must agree with its MIG-002 mapping on replay. The run UUID
  is deliberately excluded so subsequent runs resolve the same IDs.
- Submission digests use SHA-256 of `kybern-v1/contacts/submission/v1`, NUL,
  namespace, NUL, and source ID. Payload digests use Consulting's canonical
  intake fingerprint. Replay also compares every immutable intake field and
  source timestamp, so changes outside that fingerprint still cause conflict.
- Source reads use one PostgreSQL repeatable-read, read-only transaction.
  The first streamed pass validates all rows and computes the reviewed digest.
  The second reads the same snapshot and writes to the target.
- Version 1 uses a target advisory transaction lock and commits all leads and
  mappings in **one stage transaction**. Failure, cancellation, expiry, or
  conflict rolls back that attempt; retries rescan from the beginning.
- Version 2 opts into bounded transactions and durable resume, as detailed
  below. Both modes exclude concurrent contacts imports using the same lock.
- Replays preserve current lead status, assignment, notes, history, and version.
  Existing mappings without their targets, or targets without their mappings,
  are conflicts requiring investigation rather than automatic repairs.
- The final mapping count must match the reviewed contacts count. A later
  signed subset cannot silently leave mappings from removed source rows behind.
- Historical imports intentionally emit no live `consulting.lead.created.v1`
  event and send no staff notification. Run provenance is kept in the mapping
  registry plus the signed configuration/report retained by the operator.

The source checksum is SHA-256 over the literal UTF-8 prefix
`kybern-v1/contacts-snapshot/v1\n`, followed by one Go JSON-encoded contact per
line, ordered by `id::text COLLATE "C"`. Field order is id, first_name,
last_name, email, company, role, message, created_at. Nulls are retained and
timestamps are normalized to UTC. This format is versioned; changing it
requires fresh inspection and review. The checksum covers only contacts.

## Failures and limits

Reports contain run ID, scope, result, aggregate counts, bounded reasons, and
the first invalid row's one-based position in the reviewed snapshot. No row
payloads or source IDs are logged. Validation failures count as quarantined
and block the whole stage; they are **not** silently skipped, archived, or
written into a quarantine database. Resolve them through reviewed mapping
decisions or a new source snapshot, never by editing V1 in place.

This adapter streams records, retaining at most one configured batch, but keeps
the source snapshot open for the stage. It is intended for the relatively small
historical contacts set, not yet a general large-table migration engine.
Cross-stage resume, source archives, per-entity reconciliation, reviewed
principal/roster/course configuration, billing and media evidence, and all
other domain adapters remain required before MIG-003 can be completed.

## Opt-in batch checkpoints and recovery

To use batches, change the template to `"version": 2` and add
`"batch_size": 100` (allowed range 1–1000), then obtain a **new signature**.
Version 1 rejects nonzero batch sizes; version 2 requires one. This is an
explicit change in rollback behavior, not a silent upgrade of old approvals.

Migration `000035_import_checkpoints` creates three tracked shared tables:

- `import_runs`: immutable run ID, scope, intent digest, reviewed row count,
  batch size and creation time.
- `import_checkpoints`: append-only batch number, processed ordinal and
  cumulative insert/replay counts. Each receipt commits in the **same
  transaction** as that batch's domain records and legacy-ID mappings.
- `import_completions`: append-only marker written only after all reviewed rows
  and the final mapping-count check succeed.

Database constraints/triggers reject updates/deletes, out-of-order or oversized
batches, partial non-final batches, decreasing counters and premature completion.
The journal contains no contact payloads, credentials or source identifiers.
Like other application-level immutability rules, it does not protect against a
privileged database owner disabling triggers, truncating or dropping tables.

A dedicated PostgreSQL connection holds the stage's **session advisory lock**
across target transactions. The lock and writes use the same connection: losing
that backend cannot leave a runner writing without its lock. The physical
connection is discarded on exit, including cancellation and panic.

After an interruption, retain the target and rerun `apply` with the same signed
intent and run ID. Every invocation still validates the entire source checksum
and row set. Already committed batches are checked against their mappings and
immutable target intake without recreating missing records. Subsequent batches
then continue from the recorded ordinal; operational lead updates are preserved.
Actor permission and approval expiry are checked before and after each batch.

If the approval expired, the reviewer may sign a new expiry for the **same
intent**. Changes to actor, source/target, source snapshot, namespace, cutover,
batch size or other intent fields conflict with that run ID. Investigate rather
than editing receipts. A genuinely new plan needs new review and a new run ID;
existing target data still must satisfy all replay checks.

Reports distinguish `inserted`/`replayed` during this invocation, `resumed` rows
verified from earlier batches, and cumulative `processed`/`committed_batches`.
`stage_completed` means only this contacts stage completed. A failed batch run
reports `interrupted` after its run header is committed; earlier batches remain.
For an ambiguous COMMIT/network failure, report counts are a confirmed lower
bound; rerunning reads the durable journal to resolve the outcome. Do not assume
an error means zero writes. A completed run can also be rechecked without new
receipts. `validate` remains write-free and does not claim resume verification.

The down migration removes journal storage only; it does **not** undo imported
domain data or mappings. Do not downgrade an active rehearsal. To discard an
import, restore/recreate the entire isolated rehearsal database from its approved
baseline. Never manually delete receipts to force a retry.

## Verification

`make test-import-v1` exercises real PostgreSQL schema guards, source read-only
enforcement, dry validation, atomic rollback after a second-row failure,
replay, later operational updates, source/target drift, invalid contacts,
actor denial, concurrent-run exclusion, and the actual compiled CLI.
Batch verification adds partial-failure durability, separately launched CLI
resume, changed-intent rejection, expiry renewal, prefix corruption detection,
operational-state preservation and completion replay. The full integration suite
also covers journal invariants, migration 35 up/down, and lost-backend/panic lock
cleanup. No HTTP route changed; the compiled CLI is the live operator surface.

CI uses synthetic data with the pinned column inventory. For verification
against the actual 32 V1 SQL migrations, run with
`KYBERN_V1_TEST_MIGRATIONS_DIR` pointing to the unchanged pinned V1 migration
directory. The harness materializes them in fresh temporary databases, adds
synthetic contacts, then drops the databases after verification. It never
writes to the V1 repository or a V1 deployment.
