# MIG-003 Academy installment enrollment persistence evidence

Scope: internal atomic domain persistence following merged PR #200. Migration 43
and Identity/Billing/Academy composition do not enable signed operator apply,
source transformation, replay adoption, student roles or full reconciliation.
MIG-003/MIG-004 remain In Progress.

Implemented immutable Academy installment enrollment receipts and affected-row
deferred relationship guards, without editing applied migrations or adding
cross-schema FKs. Receipts preserve initial activation and current lock identity,
installment and timestamp after genuine later release. Initial two-domain digest
canonicalizes equivalent instants on copies. Exact inspection never repairs
changed rows. INSERT-only composition requires matching imported Identity and
bounded consistent domain locks; current capacity and all failures abort both
domains. Empty downgrade restores previous causation; populated downgrade locks
receipt storage and refuses destruction. Rehearsal target pin advances to exact
clean 43, not arbitrary latest; old/future/dirty targets are rejected.

Verified real PostgreSQL journeys include initial/partial/full payment,
attached overdue lock, exact inspection, duplicate refusal, missing Identity,
four racing writers with one winner, caller journal rollback, injected last-proof
rollback, current capacity rejection, immutable proof/lock/activation binding,
changed-content refusal and populated downgrade refusal with intact receipts.
Import emits zero roles/events. An actual newly persisted native settlement,
allocation, receipt and durable outbox event goes through the unchanged live
handler, releases the imported lock, preserves initial proof and replays safely.
This is an actual event/ledger lifecycle, not an invented historical event ID.

Local checks: make check passes (format, vet, OpenAPI, all tests, all command
builds); the final atomic persistence/live release journeys pass three repeated
race-enabled PostgreSQL runs on port 5435. Full migration lifecycle storage
expectations include the new table and version-aware rollback steps; no assertion,
model constraint or coverage was weakened to support migration 43.

The full PostgreSQL/Redis race-enabled suite passes on ports 5435/6380 (local
`GOFLAGS=-p=1`; CI concurrency/deadlines/assertions unchanged). Identity-role,
Academy-approval, Workforce and target-guard CLI regressions also pass using the
read-only archived V1 version-32 SQL migrations. This is compatibility coverage,
not source-custody certification. Main DB remains clean version 40 and zero test
databases remain. V1 and unrelated main-checkout work are untouched.

No new browser/HTTP/operator surface exists. See [contract](../academy-installment-persistence.md)
for the signed authority, mappings/journal/replay, roles, pending applications and
full reconciliation still required before a real V1 import is enabled.
