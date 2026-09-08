# V1 import runner — first MIG-003 increment

`cmd/import-v1` implements one complete rehearsal path: `public.contacts` in
V1 becomes `consulting.leads` in V2, with durable legacy-ID mappings. MIG-003
remains **IN PROGRESS**. Identity, Academy, Billing, Content, Workforce roster,
archive, and media adapters are not implemented by this increment. There is
no `all` or production-cutover command. Every runtime report includes
`full_migration_complete: false`.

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
be clean at schema version 34; later schema changes must explicitly revalidate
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
- A target advisory transaction lock excludes concurrent contacts imports.
  All lead inserts and mappings commit in **one stage transaction**. Failure,
  cancellation, expiry, or conflict rolls back the entire attempt. No partial
  checkpoint is claimed; retries rescan the stage from its beginning.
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

This first adapter streams records with constant row memory but keeps a source
snapshot and one target transaction open for the stage. It is intended for
the relatively small historical contacts set. Bounded batch checkpoints and
cross-stage resume, source archives, per-entity reconciliation, reviewed
principal/roster/course configuration, billing and media evidence, and all
other domain adapters remain required before MIG-003 can be completed.

## Verification

`make test-import-v1` exercises real PostgreSQL schema guards, source read-only
enforcement, dry validation, atomic rollback after a second-row failure,
replay, later operational updates, source/target drift, invalid contacts,
actor denial, concurrent-run exclusion, and the actual compiled CLI.

CI uses synthetic data with the pinned column inventory. For verification
against the actual 32 V1 SQL migrations, run with
`KYBERN_V1_TEST_MIGRATIONS_DIR` pointing to the unchanged pinned V1 migration
directory. The harness materializes them in fresh temporary databases, adds
synthetic contacts, then drops the databases after verification. It never
writes to the V1 repository or a V1 deployment.
