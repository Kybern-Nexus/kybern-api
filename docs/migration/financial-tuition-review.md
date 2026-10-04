# Signed historical student tuition review

```sh
go run ./cmd/import-v1 validate-financial-tuition REVIEW.json SIGNATURE.base64
```

This MIG-004 increment validates reviewed **historical student tuition**, current
mapped Academy pricing and imported Identity destinations. It creates no
obligations, payments, installments, applications, enrollments or student roles.
It does not replace [payment-evidence review](financial-evidence-review.md).
MIG-003 remains open: this financial dependency must be followed by the remaining
ETL adapters and complete cross-domain reconciliation.

## Why historical and current prices are separate

An existing student's agreed tuition must not silently change to the current
course price during migration. Conversely, V1's mutable `total_due` is not proof
of a contract or discount. A reviewer must check authoritative historical
pricing evidence, then sign the original amount, current catalogue amount and
their basis. Unresolved pricing must be held, never guessed or silently repriced.

Two bases are supported:

- `catalogue`: reviewed historical tuition exactly equals the explicitly signed
  current catalogue price. No historical-price override reference is permitted.
- `historical`: the two prices differ, and a separate
  `historical_price_evidence_ref` is required. Historical amount must still match
  V1's reviewed total due. Neither source nor target price is updated by this tool.

This is an operator review of pricing evidence, not an automatic discount,
refund, scholarship, invoice amendment or provider-authenticity workflow.
Current catalogue zero pricing is explicitly representable, not an omitted-field
default. Historical tuition must be positive under the existing V1 financial
source contract; free/zero historical obligations need a separately reviewed
mapping and cannot bypass its discrepancy checks. Invalid or negative amounts
are rejected. NGN amounts use exact integer kobo with no
float conversion, scaling or rounding. V1 and Academy have no per-row currency:
the reviewed NGN contract is explicit, not inferred from a provider payment.

## Operator workflow and signature

1. Use the immutable reviewed V1 snapshot at clean version 32, pinned to commit
   `8bcdc5248d998eeca681d3adf424e8693ebc5c7b` and migration tree
   `7963bd08d15a4603fd9a97c52ca65ae7fdfd3f30`.
2. Retain output from both `reconcile-financial-source CUTOVER_RFC3339` and
   `inspect-academy-enrollments CUTOVER_RFC3339`. Use the same past cutover and
   source database. Do not run against a changing live source.
3. Complete the reviewed Identity and Academy catalogue imports in an isolated
   migrated `kybern_test_*` or `kybern_rehearsal_*` target. Retain their mappings
   and provenance; never hand-create substitute destination IDs.
4. Review every source student as a candidate or explicit hold, using the
   restricted financial/contract records. Store raw contracts, invoices and
   personal evidence in restricted audit storage, not Git or public output.
5. Sign the exact review bytes with the existing trusted Ed25519 review process.
   Configure read-only `KYBERN_V1_DATABASE_URL`, `KYBERN_IMPORT_DATABASE_URL` and
   base64 `KYBERN_IMPORT_REVIEW_KEY`. Execute and retain the aggregate report.

The common signed `Config` uses version 1, scope
`financial_historical_tuition_review`, UUID run/namespace/actor, pinned source
commit/tree, exact distinct source/isolated-target database names, past cutover,
future expiry and no batching. `reviewed_at` is strictly after cutover, no later
than now and before expiry.

`source_rows` and `source_sha256` bind the financial inspector's combined ledger
count and all six financial source views. Zero ledger rows are allowed if there
are actual reviewed student billing records. `enrollment_source_rows` and
`enrollment_source_sha256` bind the enrollment inspector's student count and
source view, including cohort relationships and student timestamps/state. Both
student sets must match, and all decisions must cover them exactly once.
The two reads are separate repeatable-read/read-only transactions, not one
cross-database/source transaction; the immutable reviewed snapshot is required.

## Per-student decisions

Add a `students` array to the signed review:

```json
{
  "source_id": "<legacy student UUID>",
  "disposition": "candidate",
  "user_id": "<imported Identity UUID>",
  "course_id": "<mapped Academy course UUID>",
  "tuition_amount_minor": 20000000,
  "catalogue_amount_minor": 25000000,
  "currency": "NGN",
  "price_basis": "historical",
  "evidence_ref": "finance/student-review-001",
  "historical_price_evidence_ref": "finance/original-agreement-001"
}
```

These illustrative amounts are not Kybern pricing policy. Required amount
fields cannot be omitted or null, including an intentionally zero catalogue price. Catalogue price
must match the actual current mapped course under the target snapshot; target
price drift blocks an old review until separately reviewed and signed again.

Unresolved rows use:

```json
{
  "source_id": "<legacy student UUID>",
  "disposition": "hold",
  "hold_reason": "historical_price_unresolved",
  "evidence_ref": "finance/unresolved-001"
}
```

Hold reasons are `historical_price_unresolved`, `mapping_unresolved` or
`source_state_unresolved`. Holds carry no destination, amount, currency, basis or
historical-price reference. They account for unresolved records without
certifying their tuition. Duplicate source students and candidate person/course
pairs are rejected. A signature cannot waive financial source discrepancies.
Manual-payment evidence and installment-lock requirements remain independent
and unresolved by this pricing review.

Evidence references are opaque restricted audit references: 1–128 characters
from letters, digits and `._/-`, no personal data, secrets or free-form messages.
The tool does not open those references or authenticate original contracts.
Signature/review checks reject tampering, untrusted keys, expired/future reviews,
wrong scope/version, batching, production targets, unknown/duplicate/case-aliased
JSON fields and trailing JSON. Review is bounded to 2 MiB, 10,000 students and
20,000 combined ledger rows; the source inspectors retain their existing bounds.

## Destination and authority checks

The actor needs current `identity.legacy_import.apply`, `billing.payment.record`
and `academy.course.administer`. Suspended actors or revoked authority cannot
reuse a valid old signature. No permissions are granted.

Each candidate must have the exact V1-student-to-Identity mapping and imported
Identity provenance. Its source cohort must map to the course and cohort from
the same catalogue run, the actual course must belong to that cohort, and there
must be no existing enrollment silently adopted. Missing/wrong destinations or
cohort mappings fail closed. Account activation eligibility and enrollment
lifecycle are intentionally not approved by a tuition decision.

Academy owns the current-course price read, Identity owns principal/provenance
inspection, Billing owns historical amount validation, and orchestration owns
signed review/source/mapping coordination. Target inspection uses a bounded
repeatable-read/read-only transaction at the expected tracked schema version.
No new SQL migration or HTTP/OpenAPI surface is needed.

## Report interpretation and outstanding work

Success has `status: "tuition_review_validated_read_only"` and
`tuition_review_validated: true`. It means the signed review's accounting and
candidate checks passed, not that all students are eligible for import.
`all_student_tuition_validated` is true only when every student is a candidate;
any hold, including an all-held review, keeps it false.

Counts include students, candidates, held rows, distinct historical-price
decisions and candidate outstanding balances. `installment_evidence_required`
retains V1 payment-lock requirements. No individual student IDs, emails, course
IDs, prices, contracts or evidence references appear in output/diagnostics.

`payment_evidence_validated`, `obligations_verified`, `target_compared`,
`financially_reconciled`, `target_written` and `full_migration_complete` remain
false. Here `target_compared` means imported **Billing entities**, not the
catalogue-price comparison this preflight performs. Payment-evidence approvals
are not implicitly combined with a tuition review; later import/reconciliation
must bind both exact reviews and revalidate all relevant state.

The command exits zero only for a validated review, including properly recorded
holds. Invalid artifacts exit nonzero without a report. Source/target/authority
or domain failures emit a blocked aggregate report and exit nonzero. Treat the
review, signatures and aggregate results as migration-administrator material.

Remaining work includes waitlist-deposit allocation, explicit financial
deduplication, historically reviewed obligations/installments/receipts, atomic
enrollment/Billing persistence and per-entity V2 reconciliation. This increment
does not finish MIG-004 or MIG-003.

## Verification

Unit/contract tests cover historical pricing vs silent repricing, complete/held
coverage, missing amounts, currency, evidence, duplicates, source discrepancies,
expiry, signature trust/tampering, bounds and ambiguous JSON. The actual compiled
CLI runs after real Identity and catalogue imports against PostgreSQL, with both
generic and actual pinned V1 SQL fixtures. Source/target fingerprints and
PostgreSQL-enforced read-only connections prove no writes. The lifecycle tests
exercise target price drift, explicitly evidenced historical prices, source drift
and refreshed-but-wrong prices, wrong person/course/cohort destinations, revoked
permissions, suspended reviewer, installment obligations, replay, all-candidate
and all-held reviews, and aggregate-output privacy.
