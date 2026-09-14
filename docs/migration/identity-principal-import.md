# Reviewed Identity principal import (MIG-003 increment)

`apply-identity` imports the explicitly reviewed people from V1 `users` and
`students` into V2 Identity, including one selected bcrypt credential or no
credential when fresh setup is required. Approved aliases point to the same
V2 person. This is **isolated rehearsal tooling**, not production cutover and
not the completion of MIG-003. No new HTTP endpoint is exposed.

## Approval and operator workflow

1. Follow the [principal-review procedure](identity-principal-review.md) against
   the pinned, trusted V1 snapshot (clean migration 32). Use read-only source
   credentials. Do not edit the source database or V1 repository.
2. Apply the tracked migrations to an isolated V2 target (clean migration 38).
   Accepted names begin `kybern_rehearsal_` or `kybern_test_`; source and target
   must differ. The ordinary `kybern_v2` development database is rejected.
3. Through the normal reviewed authorization process, give the active migration
   actor `identity.legacy_import.apply`. Migration 36 registers this permission
   but grants it to nobody. `identity.admin.invite` alone cannot authorize an
   import. Pending mandatory password change also blocks the actor.
4. Use the complete principal-review template with `"version": 2` and
   `"batch_size": 100` (1–1000). Review canonical accounts, aliases, selected
   credentials or fresh setup, and any address-control evidence. Have the
   reviewer sign the exact bytes with Ed25519. Version-1 approvals remain
   read-only and are rejected by `apply-identity`.
5. Set `KYBERN_V1_DATABASE_URL`, `KYBERN_IMPORT_DATABASE_URL`, and separately
   trusted `KYBERN_IMPORT_REVIEW_KEY` as in the [runner contract](import-runner.md).
   Keep signed files and evidence access-controlled; do not publish real IDs,
   addresses, credentials or signing material in issue/PR evidence.
6. Run `go run ./cmd/import-v1 validate-identity review.json review.sig`.
   This is write-free, checking initial target conflicts or existing import
   provenance. It does not simulate all database constraints or reserve data.
7. Run `go run ./cmd/import-v1 apply-identity review.json review.sig`. Retain the
   signed review, aggregate JSON report and restricted database audit evidence.

The source count and checksum bind the entire users/students snapshot. Reviews
are limited to 2 MiB and 10,000 source rows; preparation holds a bounded set of
accounts and selected hashes in memory, not an unbounded stream. Identity uses
its own session advisory lock, held on the same connection as every target
transaction. A lost backend cannot continue writes without that lock.

## What is persisted

- The canonical source determines a stable, domain-separated UUIDv5 user ID;
  approved aliases map to that user through `shared.legacy_id_mappings`.
- Identity's own import operation validates and creates the user and optional
  selected credential. The selected credential has its own deterministic ID
  and source mapping. Excluded source credentials are never copied.
- Reviewed address-control evidence permits initial active/verified state;
  without it, the account is pending. A source role, account existence or
  Academy disciplinary status never establishes address control.
- Supported bcrypt is preserved without running a KDF during import. Live
  login verifies it and upgrades to Argon2id. The selected source's first-login
  requirement is preserved; null means mandatory password change.
- No selected credential means an account requiring fresh password setup, not
  a generated password. This increment does **not** issue or deliver setup or
  verification secrets. Those accounts are not claimed as launch-ready.

This command imports no role assignment, Workforce membership, CMP access, old
token, session or notification. No live onboarding event is emitted. The
separately approved [role stage](identity-role-import.md) handles explicit
administrator/instructor grants. Application-only/waitlist identities,
enrollment-derived student roles, Workforce roster provisioning, setup/verification
delivery and the remaining domain adapters still need implementation.

## Atomic batches, replay and recovery

Migration `000036_identity_legacy_import` creates `auth.legacy_import_receipts`
and the import permission, with a tracked down migration. Each receipt stores
the user ID, optional original credential ID, import time and a 32-byte digest
of the **original** validated Identity state. It stores no plaintext password or
extra encoded hash. The digest includes the selected encoded hash internally;
it is provenance, not a password-verification mechanism. UPDATE/DELETE triggers
make receipts immutable; foreign keys retain the original user and credential.
Privileged database owners can bypass database-level invariants and must be
controlled independently.

Each batch commits users, credentials, receipts, canonical/alias mappings and
the shared checkpoint **together**. A later row failure rolls back the entire
current batch, including earlier rows in it. Already committed batches remain.
Journal ordinals/counts describe reviewed **principals**, while `extracted` and
the signed `source_rows` count raw source accounts (aliases included).

Replay requires the same original receipt digest and mappings, and retained
original records/creation times. It never adopts an unrelated existing account,
reattaches credentials by matching email or repairs missing provenance. It also
never resets current email, account status, verification, password hash,
mandatory-change flag or revocation state. A password upgrade, reset or
suspension after import remains authoritative. Original credential rows can be
revoked but cannot be physically deleted while referenced by import receipts;
future retention tooling must explicitly account for this provenance policy.

After failure, rerun with the same signed intent and run ID. The whole source
is fingerprinted again, committed principal batches are rechecked without
rewriting them, then new batches continue. Authority and expiry are rechecked
around every batch. A renewed expiry is allowed only with a fresh signature;
changes to other intent fields (including principal ordering and batch size)
conflict with that run ID. A new run still must satisfy all receipt/mapping
checks. The final mapping count must cover exactly all reviewed users/students
and selected credentials, preventing silent completion with stale mappings.

`imported` and `replayed` count this invocation's newly processed principals;
`resumed` counts verified prior checkpoints. `processed` and
`committed_batches` are cumulative. `interrupted` means a run header exists
and earlier batches may remain. Counts on ambiguous network/COMMIT failure are
a confirmed lower bound; rerun to resolve durable state. `stage_completed`
means only this Identity stage succeeded; `full_migration_complete` stays false.
Other review counters describe initial planned state, not current live state
or completed setup delivery. Errors/output omit source payloads and hashes.

The down migrations remove receipt/journal storage, **not** imported users,
credentials or legacy mappings. Do not downgrade an active rehearsal or delete
receipts to force replay. Restore/recreate the entire isolated target from its
approved baseline when discarding an import.

## Verification

`make test-import-v1` builds and invokes the real CLI with signed files and real
PostgreSQL. It covers no-write preflight, permission separation, version-1 write
rejection, merged aliases, setup-only accounts, within-batch rollback, partial
commit/resume, changed-intent rejection, signed expiry renewal, completed/new-run
replay, lock contention, actor suspension, output privacy and source immutability.
Set `KYBERN_V1_TEST_MIGRATIONS_DIR` to the unchanged pinned V1 migrations to use
the actual legacy schema instead of the CI inventory fixture.

`make test-integration` also exercises real gateway HTTP login and first-login
password change against PostgreSQL: imported bcrypt upgrades, reruns preserve
the new hash, the old password fails, the new password succeeds, and later
email/status changes survive replay. It checks receipt immutability and original
credential retention. Migration tests exercise 36 up/down/up. These are actual
HTTP requests to the test gateway, not a claim of manual browser verification.
