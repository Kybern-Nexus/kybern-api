# Historical Academy installment relationship boundary

This records the PR #200 validation-only increment (schema 42 at that point).
The subsequent [persistence contract](academy-installment-persistence.md) adds
the internal atomic writer at schema 43. Operator commands now require clean 43;
this validator still does not grant signed write authority.

MIG-003 internal validation building block. PR #199 is merged; schema remains
42. This increment does not add a writer, signed operator apply, database schema,
HTTP endpoint, replay authority, student-role grant or learning-access grant.
Parent MIG-003/MIG-004 remain In Progress.

`academy.LegacyInstallmentEnrollmentGraph` holds the historical application,
profile and enrollment plus an optional explicitly evidenced **current active**
payment lock. The graph preserves manual enrollment lifecycle details. Manual
suspension and payment lock are independent: importing one must not erase or
invent the other. A payment lock points to the exact enrollment and installment;
its original lock instant is microsecond-precise and within the enrollment
lifecycle. Released lock history is deliberately not representable here: it
requires a later release-provenance contract, not fabricated live event IDs.

`legacyenrollment.ValidateInstallmentEnrollment` composes Academy and Billing
validation without cross-schema SQL or importing Billing into Academy:

- Both native graphs must validate, including explicit schedule amounts,
  settlement-derived thresholds and overdue/grace evidence.
- The Academy application selects installments and has a confirmed seat.
  Billing payer and subject match the applicant and application exactly.
- Seat confirmation equals **initial-threshold activation**, not final balance
  settlement. Pending/sub-initial plans cannot create a confirmed enrollment.
  They need a later separate pre-enrollment application persistence contract.
- Settlement cannot precede submission; payment cannot precede application
  creation. Application/profile/enrollment updates cannot exceed the reviewed
  Billing snapshot cutoff.
- Any unpaid overdue row requires one explicitly evidenced current lock naming
  an unpaid overdue installment in that plan. The lock cannot precede overdue
  detection or exceed the snapshot. Multiple overdue rows do not create multiple
  active enrollment locks; existing Academy storage allows only one.
- A paid plan or plan without unpaid overdue rows cannot acquire an active
  payment lock. A paid row retaining historical overdue evidence is not an unpaid
  overdue row and cannot justify current restriction.

Validation is structural compatibility, not evidence authenticity or a write
lease. A later writer must revalidate under bounded locks and compose Billing,
Academy, imported Identity eligibility, original provenance, stable mappings and
journal atomically. Current source `payment_locked`/good-standing assertions and
opaque lock evidence must still match the separately signed financial review.
This API cannot certify those source assertions by itself.

Existing full-payment validation/writers remain full-payment-only. No records
are adopted, repaired or activated by this new validation API. Candidates and
locks are redacted when formatted; errors expose no per-student content.

## Verification and remaining work

Unit tests cover initial/partial/full balances, overdue locks, independent manual
suspension, pending/sub-initial refusal, binding/timestamp failures and redaction.
Real PostgreSQL tests persist compatible native Billing candidates, verify exact
inspection, and abort a caller transaction on missing Academy lock evidence after
Billing insertion. They assert zero Academy rows/events: this is not yet a real
Academy installment import. No new browser/API surface exists.

Next: immutable Academy installment/lock receipts and insert-only persistence,
including capacity guards, safe downgrade refusal, genuine later live lock
release, exact inspection and atomic orchestration. Existing migration 41's
full-payment receipt forbids installments/locks and is intentionally unchanged.
Do not bypass it or import overdue Billing graphs as a standalone operator task.
