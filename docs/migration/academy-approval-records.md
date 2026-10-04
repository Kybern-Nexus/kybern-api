# Durable Academy migration approval records

```text
import-v1 record-academy-approval REVIEW.json SIGNATURE.base64
```

This writes **approval evidence only**, not cohorts, courses, curricula or
instructor assignments. The existing [review contract](academy-curriculum-review.md)
now accepts top-level version 2 to explicitly authorize recording. Nested
catalogue version remains 1. Version-1 signatures never authorize this command;
both versions remain usable with the read-only validation command.

Apply tracked migrations through 40 to an isolated `kybern_rehearsal_*` or `kybern_test_*`
target. Supply the source/target URLs and trusted review key as documented for
preflight. The actor additionally needs `academy.legacy_approval.record`; migration
39 creates this permission but grants it to nobody. Use the normal reviewed
authorization process, never an automatic role grant by the importer.

Before recording, source and catalogue checks rerun. A bounded write transaction
then stabilizes Identity accounts, roles, assignments and permissions with SHARE
table locks and rechecks the actor's five permissions and each instructor's
current provenance/activation/management eligibility. Lock waits are limited to
3 seconds, individual statements to 10 seconds and the write phase to 15 seconds.
This temporarily blocks relevant live Identity writes: run on an isolated
rehearsal target. Source checks still require an immutable source snapshot;
this transaction does not lock V1 or reserve any future Academy import.

## Evidence and replay

`academy.migration_approvals` retains run ID, actor, asserted approval time,
server-recorded time, exact signed review bytes, signature and **public** signing
key. It stores no signing private key, passwords or source curriculum content.
The review does contain configured course/cohort text, Identity UUIDs and opaque
evidence references. Treat records and backups as restricted migration audit
data: do not expose them through a public API, logs or general support exports.
Retention/deletion follows the operator-approved migration audit policy, not an
automatic TTL. Original source dates are not overwritten. PostgreSQL timestamps
use microsecond precision; the original approval spelling/precision remains in
the signed bytes.

First success reports `approval_recorded`, `approval_record_written=true`, and
`target_written=true`. Exact-byte/key/signature replay of the same run reports
`approval_replayed`, `approval_record_replayed=true`, and no new writes. A changed
review, expiry, signature or key under that run ID fails rather than replacing
evidence. Replaying still requires unexpired approval, matching source and current
permissions/eligibility; a stored record is not ongoing authority. An intentional
new approval (including expiry renewal or key rotation) needs a new signed run ID;
the old record is retained. Different runs are distinct attestations, not proof
that any catalogue was imported.

Concurrent identical attempts converge on one record via the primary key;
conflicting same-run input cannot overwrite it. UPDATE and DELETE are rejected
by a database trigger. These controls are not a defense against a privileged DBA
dropping/truncating tables or disabling triggers. Failed transactions create no
partial record. No shared ETL completion checkpoint is emitted because this is
an approval ledger, not completion of an import stage.

The down migration removes the approval ledger and permission, not live Academy
records. **Export/retain authorized audit evidence before a deliberate downgrade.**
Re-up creates an empty ledger; recovery does not automatically restore approvals.
Never use downgrade/re-up to conceal or replace an existing attestation.

The separately signed [version-3 catalogue importer](academy-catalogue-import.md)
consumes matching durable approval, revalidates source/authority and atomically
creates its domain rows, mappings and import receipts. This recording command grants no instructor access and leaves
`full_migration_complete=false`. MIG-003 remains In Progress.
