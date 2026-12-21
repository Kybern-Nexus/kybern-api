# Restricted Academy rehearsal archives

Policy approved by the user on 2026-09-24: **180 days**, encrypted archives,
specifically authorized migration administrators only, no public/student/
instructor API access. This increment implements local operator artifacts;
production object storage and scheduled lifecycle cleanup require deployment
configuration. It does not silently install a scheduled job.

```text
import-v1 archive-academy REVIEW.json SIGNATURE.base64
import-v1 verify-academy-archive RUN_ID
import-v1 purge-academy-archive RUN_ID
```

## Signed review and authorization

Version 1 below remains the routing/transcript-only contract. Separately signed
version 2 adds pending week recording links, assignment instructions and due dates
under an explicit `content_policy`; see [history preservation](academy-history-preservation.md).
Retention and access restrictions below apply unchanged to both versions.

Use a separate version-1 signed configuration, not a curriculum approval or
catalogue apply manifest. Include the common run fields from
[the importer contract](import-runner.md): run ID, namespace, named actor,
pinned source commit/tree, exact source/target database names, cutover, review
expiry, source row count and SHA-256. For this scope:

| Field | Required value |
|---|---|
| `scope` | `academy_restricted_archive` |
| `version` | `1` |
| `batch_size` | omitted or `0` |
| `source_rows`, `source_sha256` | exact `inspect-academy-cohorts` snapshot |
| `curriculum_rows`, `curriculum_sha256` | exact `inspect-academy-curriculum` snapshot |
| `created_at` | explicitly reviewed archive retention start, at/after cutover and not in the future |
| `retention_days` | explicitly `180`; missing/other values are rejected |
| `classification` | `restricted_migration` |
| `access_policy` | `migration_administrators_only` |
| `key_sha256` | lowercase SHA-256 of the separate decoded 32-byte encryption key |

The deadline is exactly `created_at + 180 × 24 hours`. A backdated creation time
shortens the remaining retention window; it never extends retention. Export
requires both an unexpired review and an unexpired retention window. Replay
cannot change dates, keys, signed bytes or source content under the same run.
Do not create a new run just to reset retention for the same data.

Sign exact JSON bytes with the separately trusted Ed25519 review key. The signing
workflow must authenticate the named administrator. Export requires the actor's
current `identity.legacy_import.apply`, `academy.cohort.administer`,
`academy.course.administer`, `academy.curriculum.review`, and
`academy.legacy_approval.record` permissions on a clean schema-55 isolated
`kybern_rehearsal_*` / `kybern_test_*` target. No permissions are auto-granted.
The existing Identity authorization tables are SHARE-locked during file export;
lock waits are limited to 3 seconds and the target phase to 25 seconds.

## Key and filesystem custody

Configure these separately from source/review data:

- `KYBERN_IMPORT_REVIEW_KEY`: trusted base64 Ed25519 public key.
- `KYBERN_IMPORT_ARCHIVE_KEY`: independently generated random 32-byte key,
  base64 encoded; use a cryptographic generator/approved secret manager, not a
  password, application secret, Resend key, or signing key. Prefer a fresh key
  per archive; never approach AES-GCM's 2^32-encryptions-per-key bound.
- `KYBERN_IMPORT_ARCHIVE_DIR`: an existing administrator-owned local directory
  with mode **0700**, outside the repository, frontend roots and shared/synced
  folders. The tool refuses broad permissions; it does not change them for you.
- The standard source and target database URLs are required only for export.

Keep the encryption key in a separate restricted secret store, not beside the
artifact, in a committed `.env`, in shell tracing, or in issue/PR evidence. Retain
the trusted public verification key for the same lifecycle, including rotations.
Files are mode **0600** with deterministic names `RUN_ID.karchive`. Directory and
file symlinks, broad modes, oversized files and conflicting existing files fail
closed. A no-replace hard link publishes a fully written/fsynced ciphertext file;
concurrent equal exports converge on one artifact without overwriting it.

The OS account/private directory plus encryption-key custody are the artifact's
access boundary. Export additionally checks live Identity authorization.
Offline verification/purge require the encryption key and independent trusted
review key, but not a still-running rehearsal database. They emit aggregate
metadata only, never decrypted source values. This is not an Identity-mediated
download service; removing an application role does not revoke a copied key or
OS access. Offboarding must revoke that custody as well. Same-user/privileged
filesystem tampering and key-holder forgery are outside this boundary.

## Contents, integrity and replay

Version 1 archives only these non-null fields, including empty strings:

- `cohorts.telegram_chat_id` with its source cohort ID;
- `cohort_weeks.transcript` with source week and cohort IDs.

Passwords, tokens, credentials, user profiles and week titles are never copied.
Version 1 also excludes recording links and assignment text; version 2 explicitly
preserves the additional pending fields described above. Source snapshots remain
read-only and unchanged. Archive preservation can succeed for an otherwise
invalid curriculum: this never approves/imports its operational content.
Noncanonical, duplicate and orphan archive identifiers are rejected.

AES-256-GCM, using Go's random-nonce AEAD, encrypts the values, identifiers and
exact signed review together. The format marker is authenticated. Public CLI
output contains aggregate counts, ciphertext SHA-256, classification, access
policy and deletion deadline—not plaintext field hashes or source content.
Wrong keys, modified/truncated ciphertext or an untrusted review signature fail.
The review binds the source snapshots; ciphertext integrity is protected by the
separate encryption key, not an independent signature over each archived value.

The first export reports `archive_written`; exact replay reports
`archive_replayed` with `archive_written=false` and unchanged ciphertext/hash.
Source drift, expiry, current actor suspension or changed policy blocks export.
No target DB rows, mappings, audit ledger, business events or notification jobs
are written. A filesystem export and the read-only-in-effect authorization
transaction are not one distributed transaction: after a crash/commit failure a
valid encrypted artifact can remain and must be verified/replayed, never blindly
overwritten. A crash can also leave an encrypted `.archive-*.pending` file;
operators must inventory and resolve these, without treating them as completion.

## Retention and cleanup

Verification stops at the exact 180-day deadline. Purge authenticates both the
envelope and original signed policy, refuses premature deletion, then unlinks
and fsyncs an expired artifact. Export-review expiry does not prevent later
verification/purge: the signature's authority is evaluated at its signed
creation time, while the immutable retention deadline uses the current clock.
Maintenance accepts the authenticated original source revision even after the
ETL pins a newer source; new exports still require the current pinned manifest.

This CLI **does not automatically delete files by itself**. Before using real
sensitive data, the rehearsal operator must arrange cleanup at each reported
deadline and monitor failures. Production rollout must supply a supervised
lifecycle scheduler, private storage/key policy and a backup-expiration policy
that honors the same deadline. Existing copies/backups are not deleted by this
local command. Filesystem unlink is not guaranteed physical secure erasure.
Do not claim production retention enforcement until these controls are verified.

Tampered/unreadable artifacts or lost keys are not blindly deleted by this
command. Alert the migration data owner for controlled disposal under the same
retention policy; do not turn a failed verification into indefinite retention.
Clock accuracy is an operational prerequisite. No plaintext recovery/download
command is provided by this increment.

## Scope and verification

The catalogue importer accepts nonzero routing/transcript obligations only with
an explicitly signed version-4 [archive proof](academy-catalogue-import.md#archive-proof).
It verifies the exact encrypted file, signed policy and every source-derived
archive record. Version 3 still blocks those obligations; merely having a file
does not bypass protection or authorize import.
Recordings, assignments, other restricted V1 fields and production storage are
not implemented here. `full_migration_complete=false`; MIG-003 stays In Progress.

Tests cover signed policy, encryption, integrity, exact replay, concurrent writes,
private modes/symlinks, and exact-boundary expiry/purge. The PostgreSQL integration
test compiles and runs the actual CLI against isolated source/target fixtures,
with read-only source connections, unchanged target fingerprints and current
actor authorization checks. Both the CI fixture and actual V1 SQL fixture modes
must pass before publication.

Local verification on 2026-09-24 passed `make check`, `make test-migrations`,
the full race-enabled integration suite in CI-fixture and actual-V1-SQL modes,
and the focused archive safety tests. The actual source migration tree was
`7963bd08d15a4603fd9a97c52ca65ae7fdfd3f30`. Only synthetic data was exported;
no real transcript/routing archive or production retention scheduler was created.
Publication and exact-head CI evidence are tracked on issue #71.
