# Explicit signed Academy migration apply approval

```text
import-v1 validate-academy-apply-approval APPROVAL.json APPROVAL_SIGNATURE.base64 INTENT.json INTENT_SIGNATURE.base64 ENROLLMENT.json ENROLLMENT_SIGNATURE.base64 PLAN.json PLAN_SIGNATURE.base64 PAYMENT_REVIEW.json PAYMENT_SIGNATURE.base64 EVIDENCE.json TUITION_REVIEW.json TUITION_SIGNATURE.base64
```

## Contract

This separately signed scope is `academy_enrollment_apply_approval`, version 1,
with no batching. It uses common Config fields plus:

- `reviewed_at`: after cutover, no earlier than intent review, no later than now,
  and before approval expiry.
- `intent_sha256`: SHA-256 of exact signed intent document bytes (including
  whitespace), transitively binding enrollment/financial/evidence/tuition and holds.
- `transformation`: exactly `academy_enrollment_projection_v1`.
- `target_schema_version`: exactly 50, not arbitrary latest.

Actor/run/namespace/source/target/commit/tree/count/hash/cutover must agree with
intent. Approval expiry cannot outlive intent. All prerequisites must also still
be valid; an earlier prerequisite expiry shortens the effective window. Renewed
intent bytes require renewed approval. Proposal/review signatures cannot be
reused as apply approval. Version-2 lifecycle and fee evidence are required.

The separately supplied trusted Ed25519 key must agree across all stages. The
16 KiB approval rejects unknown/duplicate/case-aliased fields and trailing JSON;
diagnostics are redacted. This is restricted operator evidence, not a live
student application approval or API request.

## Current dedicated permission

Reversible migration 44 creates `academy.legacy_enrollment.apply` and grants it
to no role. Identity import, catalogue/enrollment administration and general
review authority alone are insufficient. Assignment is a separate authorized
Identity operator decision. This work assigns it only in isolated test fixtures,
never in the main database. Down removes the key and its role assignments,
touching no unrelated permission or enrollment; re-up starts unassigned again.

The exact reviewed rehearsal target pin advances to clean schema 52. Older,
future and dirty targets fail closed. V1 source remains at its pinned version-32
contract. Approval validation does not run migrations or imports. Existing
schema-49/50/51 approvals require review and a new signature for schema 52.

## Read-only validation / writer boundary

The command repeats native [Academy/Billing projection](academy-projection.md),
source evidence, prerequisite permissions and Identity/catalogue provenance,
then checks dedicated current permission on the named rehearsal target in a
bounded repeatable-read read-only transaction. Approval validity is rechecked.

Success emits aggregate counts and `academy_apply_approval_validated_read_only`,
`apply_approval_validated: true`, `dedicated_permission_verified: true`.
`apply_enabled`, `target_written`, `full_migration_complete` remain false; holds
remain holds. No persistence adapter is reachable from this validation command.
The separate [atomic apply command](academy-atomic-apply.md) explicitly writes
selected graphs and records stable mappings and immutable replay provenance.

This approval is not a durable write lease, native graph digest or replay proof.
Actual apply rechecks authority, source/destination state and capacity under
transactional locks, builds receipt reissues at actual issuance time, and records
exact initial content with stable mappings and immutable journal atomically.
The signature never permits fabricated historical receipt issuance or bypassed
graph validation. Roles, pending applications and MIG-004 reconciliation remain
pending. No HTTP/live-flow change or production cutover; MIG-003 stays In Progress.

## Verification

Contracts cover wrong actor/run/namespace/snapshot/target, expiry, schema/transform,
trust root, substituted bytes, proposal promotion and diagnostic privacy. Real
compiled CLI tests reject missing/revoked permission and altered approval bytes,
repeat successful validation and preserve source/target/profile/payment/role/
outbox fingerprints. Migration tests cover up/down/re-up with explicit grants
removed on rollback and zero automatic grants. See [evidence](evidence/mig-003-academy-apply-approval.md).
