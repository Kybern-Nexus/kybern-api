# Signed Academy enrollment destination review

```text
import-v1 validate-academy-enrollments REVIEW.json SIGNATURE.base64
```

This command reviews the destination of existing V1 students before enrollment
import. It binds a signed decision for every source student to the aggregate
snapshot produced by `inspect-academy-enrollments`. It checks the imported
Identity user, mapped course/cohort relationship and proposed enrollment state.
It creates no applications, reservations, enrollments, roles, billing records,
messages or migration checkpoints.

This migration review does not add approval to the live self-service application
flow. New students continue to submit their form, pay, and receive enrollment
through the existing API.

## Contract

This section documents version 1 (destination-only). The same command also
accepts the explicitly signed [version-2 lifecycle/profile contract](academy-lifecycle-review.md).
Version 1 cannot contain the new fields, even as null, and is never silently
upgraded. Neither version authorizes writes or independently confirms payment.

Use the existing common `Config` fields: `version: 1`,
`scope: "academy_enrollment_review"`, a new `run_id`, `namespace`, current
`actor_id`, the pinned `source_commit` and `migration_tree`, the exact source and
isolated rehearsal target database names, `cutover_at`, `expires_at`,
`source_rows` and `source_sha256`. Omit `batch_size` or set it to zero.

The source count/hash come from the enrollment inspector, with the same cutover
timestamp and clean V1 version-32 schema. `source_rows` counts students, while
the hash also binds the inspected cohort, student lifecycle/lock, billing-status,
and payment/student relationship rows. The hash does not certify financial
amounts or references, which are excluded from this source view.

Add `reviewed_at` after cutover, no later than now, and before expiry. Then add
one decision per legacy student in `students`:

```json
{
  "source_id": "<legacy student UUID>",
  "evidence_ref": "migration/student-review-1",
  "disposition": "candidate",
  "user_id": "<imported Identity UUID>",
  "course_id": "<mapped Academy course UUID>",
  "status": "active"
}
```

Use a restricted evidence reference, not an email, token, payment reference,
credential or free-form personal explanation. This candidate names a proposed
destination; it does not approve tuition, payment, enrollment activation or a
historical lifecycle date.

An unresolved row must be explicitly held:

```json
{
  "source_id": "<legacy student UUID>",
  "evidence_ref": "migration/unresolved-student-1",
  "disposition": "hold",
  "hold_reason": "source_state_unresolved"
}
```

Allowed hold reasons are `source_state_unresolved`, `mapping_unresolved`,
`financial_evidence_pending`, `duplicate_enrollment`, and
`lifecycle_evidence_pending`. Held rows cannot carry destination IDs or status.
Every row must appear exactly once. If reviewed Identity aliases converge on the
same person and course, only one may be a candidate; hold duplicates pending
explicit application/enrollment deduplication evidence.

The verifier uses exact-byte Ed25519 signatures and the separately trusted
`KYBERN_IMPORT_REVIEW_KEY`. Unknown fields, duplicate/case-duplicate fields,
trailing JSON, altered bytes, unsupported versions, expired reviews, duplicate
students and duplicate user/course candidates are rejected. Review files are
bounded by the existing 2 MiB limit and 10,000 students. Signed files/evidence
remain restricted operator material; operator output contains aggregate counts
and the run ID only.

## Source-state rules

| Source evidence | Candidate status |
|---|---|
| `active`, explicitly unlocked | `active` |
| `active`, manually locked | `suspended` |
| `suspended` | `suspended` |
| `disqualified` | `disqualified` |
| `probation`, unknown/null status or lock | explicit hold |
| Missing cohort or invalid/post-cutover creation timestamp | explicit hold |

A completed cohort does not establish that each student completed the course.
This version therefore rejects completed enrollment candidates. It also does
not invent activation, suspension, disqualification, completion dates or reasons.
Future persistence must retain separate migration provenance and resolve the
domain's required lifecycle evidence. A manual lock is an Academy suspension
signal, never proof of an overdue installment or a shared Identity suspension.

## Target checks and output

The actor needs current `identity.legacy_import.apply`,
`academy.cohort.administer`, and `academy.enrollment.administer` permissions on
the named migrated rehearsal target. These checks grant no new permission.

For each candidate, validation requires:

- The source student's `auth.users` mapping matches the signed user exactly,
  with Identity import receipt provenance and a current user record.
- The source cohort's `academy.cohorts` and `academy.courses` mappings come
  from the same catalogue run, with the signed course matching the latter.
- The current course belongs to that mapped cohort.
- No existing enrollment for the person/course is silently adopted.

The destination review reads current mappings/receipts/records; it does not
revalidate the entire original Identity or catalogue approval. Their importer
and audit procedures remain separate requirements before cutover.

Source and target use bounded repeatable-read, read-only transactions. The source
and target snapshots are independent; this command creates no cross-database
lock or durable approval. Later persistence must repeat all relevant checks.

A successful report has `review_validated: true` and status
`enrollment_review_validated_read_only`. It contains candidate/held and proposed
state counts, current Identity activation-eligible count, aggregate source reason
codes, and `financial_review_required` equal to the candidate count. Even an
all-held review succeeds as a complete accounting of unresolved records, while
remaining ineligible for import.

`enrollment_import_ready`, `billing_reconciled`, `student_roles_assigned`,
`target_written` and `full_migration_complete` remain false. V1 student existence
supports a future synthetic application/reservation under the mapped business
policy; it does not establish payment amounts, allocations, balances or locks.
MIG-004 reconciliation and canonical application/enrollment persistence remain
required. MIG-003 stays In Progress.

## Verification

The real CLI integration test first performs the existing Identity import,
records signed catalogue approval and applies the catalogue importer. It then
runs this review with both PostgreSQL connections enforcing
`default_transaction_read_only=on`, checking database fingerprints on each
invocation. It covers missing authority, current eligibility/suspension,
incorrect mappings, omitted source decisions, stale and re-signed source drift,
manual locks, probation holds, and all-held output without implying readiness.
The same test runs using the generic CI fixture and actual V1 SQL migrations
materialized from the pinned Git commit.
