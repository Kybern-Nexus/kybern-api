# Atomic reviewed Workforce roster import

This rehearsal-only increment adds:

```text
import-v1 validate-workforce-roster ROSTER.json SIGNATURE.base64
import-v1 apply-workforce-roster ROSTER.json SIGNATURE.base64
```

The JSON contract is the [reviewed roster](workforce-roster-review.md), with
`version: 2` explicitly signed by the trusted reviewer. Version 1 remains
read-only and cannot be applied. The CLI's separately supplied Ed25519 key,
bounded-file checks, expiry, actor and rehearsal-target restrictions still apply.
No V1 database connection is needed: staff relationships come from reviewed
external evidence, not instructor/admin labels.

## Operator workflow

1. Complete Identity principal import and review account readiness.
2. Apply tracked migrations through **42** to an isolated `kybern_rehearsal_*`
   target. The ordinary `kybern_v2` database is never a roster import target.
3. Explicitly authorize the signed operator with `identity.legacy_import.apply`,
   `workforce.member.manage`, `workforce.arm_membership.manage`, and the new
   `workforce.legacy_import.apply`. Migration 38 creates but does **not** grant
   the new permission. Use the approved privileged role administration workflow.
4. Review and sign version 2 of the roster, retaining namespace, Identity UUIDs,
   evidence references and historical dates. Keep confidential evidence elsewhere.
5. Validate, then apply the same signed bytes. Set `KYBERN_IMPORT_DATABASE_URL`
   and the separately trusted `KYBERN_IMPORT_REVIEW_KEY`; never put secrets in Git.
6. Re-run after an interrupted/uncertain response. Check the report and journal;
   do not modify stored staff or fabricate new identities to make an import pass.

## Transaction and concurrency boundary

The roster remains bounded to 1,000 members and at most four arms per member.
The entire roster is one transaction, including all staff rows, receipts, and
the shared run/checkpoint/completion journal. A late failure rolls back **all**
changes. There is no partial batch resume for this format: retry reruns the atomic
stage. An already committed run is safely inspected/replayed after a lost response.

A dedicated PostgreSQL advisory lock excludes simultaneous roster imports.
Identity-owned subject row locks stabilize account state, taken in user-ID order.
Workforce-owned table locks serialize the brief import with live staff changes,
including historical records not protected by the current-member unique index.
Lock waits are bounded to five seconds. A failure leaves no partially imported
staff and can be retried after the competing work finishes. Run in an isolated
rehearsal/maintenance window, not alongside normal staff administration.

All four actor permissions, target name, clean schema version and approval expiry
are checked before writes and again before commit. No roles or permissions are
granted by the import. New active members require an active, verified imported
Identity account. Pending/suspended/ended relationships never activate Identity.

## Receipts and replay

Migration `000038_workforce_legacy_import` adds immutable member and original-arm
receipts in the Workforce schema. The member receipt hashes the reviewed initial
model and an evidence-reference digest; it does not store contracts or invitation
secrets. Original arm IDs remain explicitly linked. The shared journal binds run
ID to the whole reviewed configuration, except expiry renewal.

An exact receipt-backed replay validates original member identity, relationship,
creation timestamp and original arm identity/linkage. It does not replace current
lifecycle fields, reopen ended arms, remove subsequently assigned arms, or undo
Identity suspension. Current credentials, sessions, roles and verification state
are never rewritten. Changed evidence/initial data, missing original records,
or unrelated existing staff records fail closed. A newly signed run with the same
original roster can replay those receipts; altered run intent under the same ID
is rejected. Preserve the original array ordering and timestamp encodings for a
same-run retry; only `expires_at` may change with a renewed signature.

The external roster has no V1 staff-row identifier, so no fictitious V1 mappings
are inserted into `shared.legacy_id_mappings`. Stable imported Identity UUIDs,
deterministic member/arm IDs, Workforce receipts and the signed-run journal are
the audit trail for this stage.

## Results and exclusions

`stage_completed` means this bounded roster transaction committed or replayed.
`imported_members` and `replayed_members` describe this invocation.
`records_written` counts **new member and arm rows**, excluding internal receipt
and journal rows. Failure returns zero committed counts. A replay can write a new
run journal without creating staff rows. `access_granted: false` means no product
grant was created, not proof that a pre-existing permission cannot now be used:
an active staff relationship is one of the normal application-entry conditions.
`full_migration_complete` always remains false.

No live onboarding/status events, emails, invitations, credentials, sessions,
baseline/product role grants, client/project assignments or CMP data are emitted.
Consumers must not expect historical replay to behave like live onboarding.
No HTTP/OpenAPI route changes. MIG-003 remains In Progress.

The down migration removes receipts and the import permission, **not staff rows**.
This destroys import provenance and therefore blocks later replay rather than
adopting existing rows. Do not downgrade a populated rehearsal you intend to
resume; restore the reviewed backup if provenance must be recovered.

## Verification

The actual signed CLI is tested with real PostgreSQL after a real Identity import.
Cases include version-1 write denial, permission/account denial, late write rollback,
concurrent-import exclusion, first apply, same/new-run replay, evidence drift,
receipt immutability, read-only preflight, and real service-driven arm assignment,
suspension and offboarding followed by non-mutating replay. Table fingerprints
check unchanged Identity state, sessions, messages and replayed staff/history.
Tracked migration tests exercise schema 38 up/down/up and ungranted permissions.
