# Read-only native Academy enrollment projection

```text
import-v1 preview-academy-projection INTENT.json INTENT_SIGNATURE.base64 ENROLLMENT.json ENROLLMENT_SIGNATURE.base64 PLAN.json PLAN_SIGNATURE.base64 PAYMENT_REVIEW.json PAYMENT_SIGNATURE.base64 EVIDENCE.json TUITION_REVIEW.json TUITION_SIGNATURE.base64
```

## Purpose and prerequisites

This preview transforms the [version-2 lifecycle/profile review](academy-lifecycle-review.md)
and [native Billing projection](financial-projection.md) into linked native
Academy application/profile/enrollment candidates. It uses the same bounded,
exact-byte signed artifacts and environment as the financial preview. Existing
current actor permissions, source hashes, Identity receipts, catalogue mappings,
source-state rules and signed proposal/hold decisions are rechecked read-only.

Version-1 enrollment evidence is rejected rather than upgraded. Version-2
explicit payment fees and renewed financial intent are also required. Held
students remain held. Empty historical profile fields stay empty; this does not
change the modern live complete-form requirement or add student approval.

## Cross-domain relationship

The materializer builds Billing candidates itself from the signed reviews and
fresh source snapshot, rather than accepting arbitrary caller-supplied payment
graphs. It then uses existing cross-domain relationship validators:

- Full payment requires a fully paid Billing obligation and exact agreement
  between Billing `PaidAt` and reviewed Academy `payment_confirmed_at`.
- Installments require the exact Billing initial threshold/plan activation time,
  not the eventual full-payment time or an approximate settlement time.
- Payer user and application/payment subject identities must agree. Obligation
  creation cannot precede the reviewed application start; collection settlement
  cannot precede the reviewed form submission.
- Native Academy chronology and field validation apply, with lifecycle dates
  bounded by the signed cutover and exact at PostgreSQL microsecond precision.

A valid signature does not make an incorrect threshold date true. A mismatch
blocks projection without editing the signed review or silently correcting it.

## Stable identities and reconstructed timestamps

Application IDs use the same existing typed financial-entity derivation as
Billing's reserved application subject. Profile, enrollment and current payment
lock IDs use distinct kinds within the namespace/source-database/student identity
derivation. Run IDs, preview wall-clock time and raw private fields are not row
identity. Changing a rehearsal run does not produce duplicate candidates.

These are reconstructed candidate records, not adopted original application
rows. Application creation/start use the reviewed start date; application update
uses reviewed confirmation. The synthetic historical profile's creation/update
use reviewed submission, not a claim that an original V1 profile row existed at
that instant. Enrollment creation and activation/restriction dates are supplied
explicitly by the review. Financial receipt reissues retain their separate,
provisional preview issuance time and require rebuilding at actual apply.

## Independent restrictions

Manual suspension/disqualification and its opaque reason code remain Academy
status history. Payment locks are separate restrictions, derived only from the
explicit signed current-lock installment evidence. A lock references the stable
native installment ID and preserves its reviewed lock time. It does not turn an
active enrollment into a manual suspension or clear a manual restriction.

Enrollment update time advances to the current lock date if that is later than
its manual status/activation time; status-change time is not rewritten by a
payment lock. Native installment relationship validation checks unpaid overdue
compatibility. No past released lock, live activation event, reservation or
onboarding event is invented.

## Output and authority boundary

The [separate apply approval and permission](academy-apply-approval.md) now have
a read-only validator. This preview remains non-apply evidence; the current
reviewed target pin is schema 48 rather than the older schema-43 deployment.

Success has `status: "academy_projection_validated_read_only"` and
`academy_projection_validated: true`. Only aggregate `enrollment_graphs`,
`full_payment_graphs`, `installment_enrollment_graphs`,
`current_payment_locks` and existing proposal/hold metadata are emitted.
Profiles, native IDs, payment references and supporting evidence are not output.
Native projection diagnostic formatting is redacted.

`apply_enabled`, `target_written` and `full_migration_complete` remain false.
The CLI never calls persistence adapters, assigns roles, sends messages, writes
mappings/journal or adopts existing applications. The standalone snapshots are
not an atomic write lease; actual apply must recheck source, current authority,
destinations, capacity and immutable provenance under the dedicated transactional
write contract. Roles and MIG-004 reconciliation remain pending. No HTTP/schema
change or production cutover is enabled; MIG-003 remains In Progress.

## Verification

Tests cover signed full/initial threshold disagreement, active/manual restricted
and overdue-lock graphs, empty historical profiles, hold preservation, stable
typed IDs, repeated materialization and redacted diagnostics. The actual compiled
CLI checks source/target fingerprints, revoked authority and source/byte drift.
The real Identity/catalogue import journey supplies destination provenance.
Native Billing and Academy adapters insert and inspect a projected installment
relationship inside one deliberately rolled-back isolated transaction; the CLI
itself remains read-only. Completion evidence is recorded after verification in
[the increment evidence](evidence/mig-003-academy-projection.md).
