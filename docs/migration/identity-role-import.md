# Reviewed historical Identity roles (MIG-003 increment)

`validate-identity-roles` and `apply-identity-roles` handle explicitly approved
`platform.admin` and `academy.instructor` assignments for previously imported
people. This is a separately signed **rehearsal-only** stage. An account import
approval, V1 role label or matching email does not authorize privilege. No new
HTTP endpoint or live onboarding behavior is introduced.

Student roles remain enrollment-derived and are rejected here. Workforce,
employment, business arms, course assignments and CMP access are not inferred
or created. Retain evidence supporting each historical privileged assignment:
an evidence reference is an attestation, not independent proof of employment.
This migration exception is not self-registration for new instructors.

## Operator approval

1. Complete the [principal import](identity-principal-import.md) against the
   pinned read-only V1 snapshot (migration 32). Every original principal receipt
   and canonical/alias mapping is rechecked; missing prerequisites are not repaired.
2. Use an isolated migration-40 target named `kybern_rehearsal_*` or
   `kybern_test_*`, different from the source. Ordinary `kybern_v2` and production
   targets are rejected. Preserve trusted snapshot provenance and the separately
   managed Ed25519 review key described in the [runner contract](import-runner.md).
3. Provision the target role catalogue through the normal reviewed bootstrap
   process. This tool creates no roles, permissions or role-permission links.
   Review actual role IDs, keys and complete permission lists through restricted
   catalogue access. Identical role keys do not guarantee identical privileges.
   Migration 40 seeds `platform.admin` and `academy.instructor` with permission
   links. Do not recreate them or approve an assumed empty permission set. Newly
   signed reviews must bind the entire actual set; old narrower approvals remain
   conflicts rather than silently acquiring the seeded privileges.
4. The active actor needs `identity.legacy_roles.apply` **and**
   `identity.admin.invite` for administrator grants and/or
   `academy.instructor.invite` for instructor grants. Pending mandatory password
   change blocks the actor. Migration 37 registers the new permission but grants
   it to nobody. Account-import permission alone is insufficient.
5. Copy the full original principal configuration, change scope to
   `identity_roles`, choose a new run ID, retain version `2` with batch size
   1–1000, and add the assignments below. Original principal/credential/address
   decisions must still match receipts. Sign the complete JSON file anew.
6. Run `go run ./cmd/import-v1 validate-identity-roles roles.json roles.sig`,
   then `go run ./cmd/import-v1 apply-identity-roles roles.json roles.sig`.
   Use the same source/target/key environment variables as the principal stage.
   Retain signed reviews, evidence and aggregate reports with restricted access.

This is a **fragment** for the full configuration, not runnable approval:

```json
{
  "scope": "identity_roles",
  "version": 2,
  "batch_size": 100,
  "assignments": [
    {
      "principal": {"table": "users", "id": "1"},
      "role_id": "44444444-4444-4444-8444-444444444444",
      "role_key": "academy.instructor",
      "expected_permissions": ["academy.course.manage"],
      "evidence_ref": "restricted-role-review-001",
      "granted_at": "2026-09-09T12:00:00Z"
    }
  ]
}
```

Replace samples using actual reviewed evidence. Principal references must be
canonical, not arbitrary V2 IDs or aliases. Each principal/role pair appears
at most once; self-grants to the migration actor are rejected. Permission keys
must be sorted, distinct and match the **entire** current set (maximum 128).
An empty array explicitly means no permissions. Catalogue drift blocks even
replay; the importer never rewrites the catalogue to force a match.

Grant time cannot precede subject creation or exceed cutover. Optional
`expires_at` must follow grant time; historically expired assignments are
allowed but confer no current access. Initial grants require a currently active,
email-verified imported subject. A verified setup-only subject may hold a grant
but cannot sign in until separate password setup completes. `granted_by` records
the migration actor, not an invented V1 administrator. JSON is bounded to 2 MiB,
10,000 source rows and 10,000 assignments, with strict fields/duplicates/nesting.

## Persistence and replay

Tracked reversible migration `000037_identity_legacy_roles` creates
`auth.legacy_role_import_receipts`: immutable original-intent digests,
assignment/user references and import times. Foreign keys retain the imported
principal provenance and original assignment. Evidence is represented by a
digest, not the raw reference or document.

Identity owns validation and persistence. Each bounded transaction commits the
assignment, receipt, synthetic mapping and shared checkpoint together. Mapping
source `identity_role_reviews` has an opaque ID hashing canonical table/ID and
role key. A domain-separated UUIDv5 names the assignment independently of run ID.
V1 had no assignment record to reuse, so mapping method is `synthetic`.

The stage shares the principal-import advisory lock on the same dedicated
connection. Writes briefly hold shared locks on role/role-permission tables and
the subject row, preventing catalogue or subject-status changes during a grant
transaction. Catalogue mutations can wait for the current batch. Read-only
preflight uses repeatable read; it is not a reservation or a simulation of every
write constraint.

Replay checks original approval and retained assignment identity, subject, role,
granting actor and grant timestamp. It preserves later revocation/expiry changes
and account suspension. An unrelated current assignment is never adopted.
Missing receipt/mapping/assignment or different original approval blocks rather
than triggering repair. Regrant after revocation belongs to normal authorization.

After interruption, reuse the same intent/run ID: prior batches are verified
and remaining batches continue. Only freshly signed approval-expiry renewal may
change within a run. Changes to evidence, role ID, permissions, grant time,
ordering or batch size conflict. A new run must still agree with original
receipts. The final synthetic mapping count must equal the reviewed assignment
count; stale mappings block completion. Actor authority and expiry are rechecked
around every batch, including resumed ones.

`extracted` counts source accounts; `validated`, `inserted`, `replayed`,
`resumed` and journal ordinals count assignments. `validated` is populated by
preflight. `processed`/`committed_batches` are cumulative; other progress counts
describe this invocation. After ambiguous COMMIT/network failure, counts are a
confirmed lower bound; rerun resolves durable state. An error does not mean
earlier batches disappeared. `stage_completed` is not full migration:
`full_migration_complete` stays false. Output omits source IDs, emails,
credentials, evidence references and permission lists.

Down removes receipts/permission registration, **not** assignments or mappings.
Never downgrade an active rehearsal or delete receipts to regrant access.
Recreate the whole isolated target from its approved baseline to discard an
import. Original assignments cannot be physically deleted while receipts refer
to them; future retention tooling must respect this policy. Privileged database
owners require independent controls.

## Verification and remaining work

`make test-import-v1` runs real signed CLI processes against PostgreSQL, covering
missing prerequisites, authority separation, unverified subjects, unrelated
grants, batch rollback, durable resume, expiry renewal, changed intent,
revocation/suspension-safe replay, permission drift, immutable receipts, stale
mappings and lock contention. Set `KYBERN_V1_TEST_MIGRATIONS_DIR` to materialize
the unchanged pinned V1 SQL schema; source fingerprints must remain identical.

`make test-integration` also sends real HTTP requests to the test gateway: an
instructor-invitation request gets 403 before the grant, 201 after the reviewed
admin grant, then 403 after revocation in the same session. Replay does not
restore access. Migration tests cover 37 up/down/up. These are CLI/network-HTTP
checks, not manual browser verification.

Historical role import emits no onboarding notifications. Setup/verification
delivery, Workforce rosters, enrollment-derived student roles, remaining domains,
cross-stage ordering and reconciliation remain MIG-003 work. Imported accounts
are not declared launch-ready by this stage.
