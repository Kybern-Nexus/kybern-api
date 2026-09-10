# Identity principal-review preflight

This MIG-003 preflight validates the decisions needed **before** importing
Identity principals. `inspect-identity` and `validate-identity` do not migrate
accounts. A separately approved version-2 [write adapter](identity-principal-import.md)
now provides `apply-identity`; a version-1 signature never authorizes writes.
Successful output is `review_validated`, with `imported: 0` and
`full_migration_complete: false`.

## Why a separate review step

V1 splits people between `users` and `students`. Matching normalized email
addresses are a collision to review, not automatic proof of the same person.
The signed review must account for every row exactly once, choose the canonical
source for each person, explicitly group approved aliases, and choose either
one source password credential or fresh password setup. No implicit merge,
credential selection, account activation, employment inference or role grant is
allowed.

This step covers only those two source tables. Application-only and waitlist
identities, enrollment-derived student roles, Workforce roster evidence,
archives, and payment-derived verification remain future MIG-003 work.

## Operator procedure

1. Use the trusted, pinned, isolated V1 snapshot described in
   [the importer contract](import-runner.md). Keep its connection read-only.
2. Run `go run ./cmd/import-v1 inspect-identity` with
   `KYBERN_V1_DATABASE_URL`. The aggregate inspection returns users/student
   counts, additional duplicate-email rows, invalid email counts, supported
   bcrypt counts, unsupported/missing credential counts and the snapshot digest.
   It does not export names, emails, source IDs or credentials. Operators review
   actual account evidence through their restricted source-data access process.
3. Prepare the principal review below. Retain it as a restricted artifact;
   source IDs and address-control evidence references are not public metadata.
4. Have the designated reviewer sign the exact JSON file bytes with Ed25519.
   Use the same detached base64 signature and separately trusted
   `KYBERN_IMPORT_REVIEW_KEY` procedure as the contacts importer.
5. Set `KYBERN_IMPORT_DATABASE_URL` to a clean schema-version-37 rehearsal
   database. The active reviewing actor must have the existing administrator
   onboarding permission `identity.admin.invite`, with no mandatory password
   change pending. This gate authorizes the admin-only read preflight; it does
   not grant authority to any proposed imported person.
6. Run `go run ./cmd/import-v1 validate-identity review.json review.sig`.
   Resolve reported blockers through review; never edit V1 to force acceptance.

Both source and target transactions are read-only. The target uses a
repeatable-read snapshot, checks reviewer authority and approval expiry, and
checks proposed normalized emails and deterministic IDs through Identity's
repository. Existing target accounts block this initial-create review; matching
email does not authorize attaching legacy credentials to an existing account.
Version 2 instead requires `identity.legacy_import.apply` and permits verified
receipt-and-mapping replays of previously imported principals. Unrelated target
accounts are never adopted. The preflight is not a reservation: apply rechecks authorization,
source/target conflicts and every decision in its write transaction.

## Signed configuration

This is an illustrative template, not runnable approval. Replace the sample
IDs, times, source count and checksum. Common fields have the same bounds as the
contacts configuration, except scope is `identity_principals`, version is `1`,
and batching is forbidden for that read-only version. For the write-capable
contract, use version `2` and `batch_size` from 1–1000 with fresh approval.
The complete review is limited to 2 MiB and 10,000
source rows. Oversized sources block rather than returning a partial success.
JSON rejects unknown keys, nested duplicate/case-duplicate keys and nesting
beyond 16 levels.

```json
{
  "version": 1,
  "scope": "identity_principals",
  "run_id": "11111111-1111-4111-8111-111111111111",
  "namespace": "22222222-2222-4222-8222-222222222222",
  "actor_id": "33333333-3333-4333-8333-333333333333",
  "source_commit": "8bcdc5248d998eeca681d3adf424e8693ebc5c7b",
  "migration_tree": "7963bd08d15a4603fd9a97c52ca65ae7fdfd3f30",
  "source_database": "kybern_rehearsal_v1",
  "target_database": "kybern_rehearsal_v2",
  "cutover_at": "2026-09-09T12:00:00Z",
  "expires_at": "2026-09-09T14:00:00Z",
  "source_rows": 2,
  "source_sha256": "REPLACE_WITH_INSPECT_IDENTITY_OUTPUT",
  "principals": [
    {
      "canonical": {"table": "users", "id": "1"},
      "sources": [
        {"table": "users", "id": "1"},
        {"table": "students", "id": "44444444-4444-4444-8444-444444444444"}
      ],
      "credential_source": {"table": "users", "id": "1"},
      "require_password_setup": false,
      "address_control": {
        "evidence_ref": "restricted-review-001",
        "verified_at": "2026-09-09T11:00:00Z"
      }
    }
  ]
}
```

Every canonical and credential source must belong to its group's `sources`.
All grouped rows must normalize to the same email, and an email cannot appear
in multiple groups. Differently addressed accounts cannot be merged by this
version of the review contract. Missing and repeated source references block.
This deliberately excludes typo corrections and existing-account linking until
their separate evidence and safe write behavior are implemented.

To require fresh password setup, set `require_password_setup` to `true` and omit
`credential_source`. An unsupported hash may not be selected; choosing setup or
another supported credential is an explicit reviewed resolution. Omitted source
credentials count as excluded, but are not copied, archived or deleted by this
read-only step. Source `is_first_login` belongs to the selected credential:
null becomes `true` and increments `first_login_fallbacks`.

Without `address_control`, the proposed user stays pending and needs new email
verification; this stage does not dispatch verification. With it, the preview
can propose active/verified state. The proof
time must fall between account creation and cutover. The reviewer must retain
actual evidence: an evidence reference is an attestation, not independent
verification by the tool. Account existence, a V1 role, or the student row alone
does not prove address control. No raw V1 payment flag is accepted here as proof.

## Identity-owned validation and preview rules

- Emails use `identity.NormalizeEmail`; canonical spelling is trimmed and kept.
- A proposed UUID uses the configured namespace and the domain-separated name
  `kybern-v1/identity/principal/v1`, NUL, canonical source table, NUL, canonical
  source ID. Canonical choice is therefore identity-significant and reviewed.
- Account creation is the earliest trustworthy non-null creation time among
  the approved merged sources. If all are null, cutover is the explicit fallback
  and is counted. Future/invalid source times block. A selected credential keeps
  its source creation time; a null credential time falls back to account creation
  and is counted separately.
- Identity validates bcrypt prefixes `2a`, `2b`, `2y`, exact encoded length,
  decimal work factor, canonical bcrypt-base64 salt/checksum, and the existing
  live-authentication maximum cost of 14. This structural preflight runs no KDF
  and cannot prove the user knows the password. Live login remains responsible
  for verification and upgrading bcrypt to Argon2id after success.
- V1 role names never produce role assignments, Workforce memberships or CMP
  access. Academy suspension/disqualification does not alter Identity status.

The six selected fields are `id`, `email`, `password_hash`, `is_first_login`,
`created_at` and `role` from each source table. All other field dispositions
remain tracked by the MIG-001 mapping contract, not claimed as imported here.
Reset/verification tokens, pending email changes, sessions and revoked-token
hashes are never selected. Selected legacy bcrypt hashes are read only for
validation, the internal source checksum and selected-credential import/replay,
never sent to logs or JSON output.
The implementation does not promise cryptographic erasure of Go-managed strings.

The checksum is SHA-256 over `kybern-v1/identity-principals-snapshot/v1\n` followed
by a Go JSON array per line: source table, source ID, email, encoded hash,
first-login flag, UTC creation time, role. Nulls are retained; rows sort by source
table then source ID using PostgreSQL `C` collation. Only the aggregate checksum
leaves inspection. It binds the reviewed snapshot, not the authenticity of the
source server. Changes to excluded token/profile fields are deliberately not
part of this Identity fingerprint.

## Verification and limits

`make test-import-v1` includes a real PostgreSQL lifecycle and separately built
CLI processes using signed files. It checks approved merging, unreviewed
collisions, unknown credentials, evidence timing, missing rows, changed source
credentials, existing target accounts, unauthorized/suspended reviewers,
tampered signatures, repeat validation, privacy-safe output, and zero writes.
Use `KYBERN_V1_TEST_MIGRATIONS_DIR` to materialize the unchanged V1 SQL migrations
instead of the CI column-inventory fixture. No browser route changed: the live
operator surface for this increment is the CLI.

Validation counts describe a proposed plan, not persisted users or completed
credential setup. On a blocked review, counters may include partial successful
checks; only `review_validated` means the whole preflight passed. Principal and
credential persistence, legacy mappings and upgrade-aware replay are covered by
the [write adapter](identity-principal-import.md). Separately reviewed privileged
assignments use the [role importer](identity-role-import.md). Student roles,
Workforce provisioning, verification/setup delivery and cross-domain reconciliation
remain open.
