# Signed Academy lifecycle and historical profile review

## Boundary

`import-v1 validate-academy-enrollments REVIEW.json SIGNATURE.base64` now accepts
version 2 in the existing `academy_enrollment_review` scope. All common metadata,
exact-byte Ed25519 signatures, source snapshot coverage, restricted evidence,
current authority, Identity provenance and catalogue destination checks from the
[enrollment review](academy-enrollment-review.md) still apply.

This is an explicit human-reviewed historical claim, not a new student approval
step. It creates no records, roles, messages, mappings or checkpoints. It neither
checks financial thresholds independently nor enables financial/Academy apply.
The main database and live self-service application flow are unchanged.

## Version-2 candidate fields

Each candidate retains `source_id`, `evidence_ref`, `disposition`, `user_id`,
`course_id` and `status`, and additionally requires:

- `cohort_id`: the canonical UUID of the actual mapped cohort containing the
  mapped course; arbitrary valid destination UUIDs are rejected at runtime.
- `lifecycle`: the object below, with all required dates supplied explicitly.

```json
{
  "application_started_at": "2025-01-01T09:00:00Z",
  "application_submitted_at": "2025-01-01T09:30:00Z",
  "payment_confirmed_at": "2025-01-02T10:00:00Z",
  "enrollment_created_at": "2025-01-02T10:00:00Z",
  "activated_at": "2025-01-02T10:00:00Z",
  "evidence_ref": "migration/lifecycle-1",
  "profile": {
    "first_name": "Example",
    "last_name": "Student",
    "evidence_ref": "migration/profile-1"
  }
}
```

These are illustrative dates, not defaults. Required dates are nonzero,
PostgreSQL-microsecond-exact and no later than the signed cutover. Native Academy
graph validation checks start/submission/confirmation/enrollment/activation
chronology. No timestamp is inferred from legacy student creation, cohort
completion or the current clock. Never invent dates to make a review pass: use
an explicit `lifecycle_evidence_pending` hold until the evidence is resolved.

`payment_confirmed_at` is only reviewed here. A future Academy projection must
require exact agreement with Billing's full-payment or initial-installment
threshold instant. A signature alone does not prove the threshold was reached.
The temporary native graph used to validate Academy shape is never persisted
or emitted and supplies no financial authority.

## Restrictions and unknown profile data

Active candidates cannot carry restriction dates or a reason. Suspended
candidates require `suspended_at` and the exact `reason_code`
`historical_administrative_suspension`; disqualified candidates require
`disqualified_at` and `historical_disqualification`. These dates must follow
activation, be microsecond-exact and be no later than cutover. The other
restriction date must be absent. Free-form private reasons are not accepted;
keep supporting details in the restricted lifecycle evidence reference. Existing
source status/manual-lock rules still apply; probation/completed/unresolved
states are not promoted to active candidates.

The `profile` object and its restricted `evidence_ref` are required. Optional
historical fields are `first_name`, `last_name`, `phone`, `current_role`,
`learning_goal`, `experience_level` and nullable/optional boolean `has_laptop`.
Existing native field limits/validation apply. Unknown fields remain empty or
nil; an evidence-backed empty profile is permitted for retrospective history.
This does not relax the live application's complete-form requirements.

Held decisions cannot carry destination, status or lifecycle data. Version 1
cannot acquire `cohort_id` or `lifecycle`, including explicit null values.
Unknown/duplicate/case-aliased JSON fields and trailing documents are rejected.
Review structures redact diagnostic formatting; signed files remain restricted
because they contain profile data. CLI output remains aggregate-only.

## Output and downstream intent

`lifecycle_evidence_reviewed` counts validated version-2 candidates and is zero
for version 1. It is not a readiness count. `enrollment_import_ready`,
`billing_reconciled`, `student_roles_assigned`, `target_written` and
`full_migration_complete` remain false, including all-held reviews.

Changing review bytes/version requires renewing the separately signed
[financial write-proposal intent](financial-write-intent.md), including its
enrollment-review hash, proposal digest, review time and signature. Old intent
is rejected rather than silently granting broader authority. Intent validation
and the native Billing preview accept the renewed version-2 review read-only.

## Verification

The read-only [native Academy projection](academy-projection.md) now consumes
version-2 evidence and binds it to Billing thresholds; this review alone remains
an unconfirmed claim. Projection still grants no apply or role authority.

See [completion evidence](evidence/mig-003-academy-lifecycle-review.md). MIG-003
and MIG-004 remain In Progress. Native Academy projection, authorized atomic
apply, provenance mappings/journal/replay, roles and reconciliation are separate
remaining work; no production cutover is authorized.
