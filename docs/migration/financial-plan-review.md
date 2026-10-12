# Signed historical obligation/allocation preflight

For explicitly re-signed version 2 plans, see
[historical installment/lock review](financial-installment-review.md). Version 1
below remains supported without installment approval; it is never auto-upgraded.
Version 3 explicitly adds [receipt/reissue decisions](financial-receipt-review.md)
without silently extending the scope of existing signatures. Version 4 consumes
version-3 payment evidence carrying the signed duplicate-reference review;
version 5 consumes version-4 artifact-bound evidence. Both account for selected
economic payment rows instead of all raw ledger rows.

```sh
go run ./cmd/import-v1 validate-financial-plan \
  PLAN.json SIGNATURE.base64 \
  PAYMENT_REVIEW.json PAYMENT_SIGNATURE.base64 EVIDENCE.json \
  TUITION_REVIEW.json TUITION_SIGNATURE.base64
```

This MIG-004 increment **connects the two previous reviews** to an explicit
historical financial proposal. It accounts for every settled source ledger row
as allocated to one reviewed student obligation or explicitly held. It verifies
proposed balances without importing operational records, applications,
enrollments, roles, receipts or installments. MIG-003/MIG-004 remain In Progress.

## Prerequisites and trust

Retain the exact signed [payment-evidence review](financial-evidence-review.md)
and [historical tuition review](financial-tuition-review.md), including their
original signature files and exact normalized evidence bytes. Both prerequisite
reviews and the new plan must verify under the same separately configured
trusted Ed25519 public key. The plan hashes the exact prerequisite review bytes;
the payment review already hashes the evidence bytes. No signature is silently
upgraded or treated as permission to write.

The actor, source/target database, pinned commit/tree, cutover, combined ledger
count and financial source checksum must match in all three reviews. Each review
must still be unexpired; the plan's review time must be no earlier than either
prerequisite's review time. Namespace/run IDs may differ: the exact signed review
hashes link their intents, not assumed shared run IDs. A trusted-key change
requires re-verification/new signatures for the complete bundle, not mixed-key
approval composition.

Runtime repeats both preflights, including current actor authority, source and
destination checks, then rereads the same financial snapshot for allocation
validation. Source/target reads are separate bounded read-only transactions,
not one atomic cross-database snapshot or authority lease. Use an immutable
reviewed V1 source and supervised isolated target. Later writes must revalidate
all state; this report is not a durable financial approval.

Provider/receipt/contract authenticity remains the authorized human reviewer's
responsibility. The tool does not fetch provider transactions or authenticate
original evidence. Do not populate provider evidence by copying source rows.

## Plan contract

Use standard signed `Config` version 1 with scope
`financial_obligation_allocation_review`, canonical UUID run/namespace/actor,
the pinned source revision/tree, past cutover, exact distinct source/isolated
target names and future expiry. No batching or apply mode. Source pin remains
clean V1 version 32, commit `8bcdc5248d998eeca681d3adf424e8693ebc5c7b`, migration
tree `7963bd08d15a4603fd9a97c52ca65ae7fdfd3f30`.

Add `reviewed_at`, `payment_review_sha256`, `tuition_review_sha256`,
`obligations` and `allocations`. Digests are lowercase 64-character SHA-256 of
the exact prerequisite review files, not reconstructed JSON or signature files.
Obligations cover **every tuition candidate exactly once**; tuition-held students
cannot carry an obligation. No candidate/student/course destination is invented
or bypasses the prerequisite's imported Identity/catalogue provenance checks.

```json
{
  "source_student_id": "<reviewed V1 student UUID>",
  "amount_due_minor": 20000000,
  "currency": "NGN",
  "created_at": "2026-01-01T12:00:00Z",
  "evidence_ref": "finance/original-obligation-001"
}
```

Illustrative values are not real pricing policy. Amount must equal the reviewed
historical tuition exactly and be positive NGN integer kobo. Creation time must
be nonzero, no later than cutover and no later than any payment allocated to it.
The reviewer must supply genuine obligation-creation evidence; this tool never
uses the current clock, cohort start, student creation or payment time as an
automatic substitute. Synthetic application/payment IDs and operational lifecycle
timestamps remain the later persistence adapter's responsibility.

For versions 1–3, every row of `payment_history` and `waitlist_transactions`
appears exactly once in `allocations`, with its original table and source ID.
Version 4 covers exactly the selected rows in the signed version-3 evidence
document. Same-payment aliases and undecided duplicate-group rows remain in the
source audit but have no allocation, receipt, installment payment, or Billing
transaction. Distinct-payment members remain individually covered. An allocation
uses:

```json
{
  "source_table": "payment_history",
  "source_id": "1",
  "disposition": "allocate",
  "source_student_id": "<reviewed V1 student UUID>",
  "evidence_ref": "finance/allocation-001"
}
```

This version assigns the **entire verified transaction amount** to one reviewed
obligation: no guessed split, leftover subtraction or refund. It requires the
same normalized payer email. Student-ledger payments must remain with their
original student, even if another student has the same email. A tuition candidate's
own student payments cannot be held to lower their balance silently.

Waitlist deposits can be assigned only by an explicit signed allocation to a
reviewed candidate, with matching payer and sufficient remaining obligation.
Matching email is a consistency check, not proof of course choice: the human
reviewer must establish the deposit's intended course/person association and
retain that evidence. The tool never automatically links a deposit to a student
or assumes a paid waitlist record establishes a new enrollment. Unresolved or
standalone waitlist applicants require later canonical application/enrollment
adapters and remain held here.

```json
{
  "source_table": "waitlist_transactions",
  "source_id": "<source transaction UUID>",
  "disposition": "hold",
  "hold_reason": "destination_unresolved",
  "evidence_ref": "finance/unresolved-deposit-001"
}
```

Holds carry no student destination. Reasons are `destination_unresolved`,
`duplicate_review_required` or `financial_review_pending`. Holds account for
unresolved evidence; they cannot waive source duplicate-reference discrepancies,
skip a candidate's payment, certify an amount, or authorize loss of funds.
Source reference duplication and reused provider IDs still block prerequisites.

Missing/extra/duplicate obligations or allocations, wrong owners, invalid dates,
currency/tuition mismatch and overpayment fail closed. Integer arithmetic checks
each allocation against `due - already_allocated` before adding; no overflow,
float conversion, rounding or combined cross-ledger gross total is used.

## Results and outstanding scope

Success reports `status: "financial_plan_validated_read_only"` and
`plan_validated: true`, with counts of proposed obligations, allocated/held
payments, tuition-held students, and pending/partial/fully-funded proposals.
Those financial-state counts describe **this proposed allocation**, not imported
or activated records. Any held payment/student remains unresolved even when
the plan is internally valid. Zero operational rows are written.

V1 payment-lock requirements are retained in `installment_evidence_required`.
Current Academy installment terms do not establish a historical installment
agreement or its due dates. No overdue status/lock is fabricated from a partial
balance. `external_authenticity_verified`, `installments_verified`,
`receipts_verified`, `target_compared`, `financially_reconciled`, `target_written`
and `full_migration_complete` remain false.

Next required work includes explicit historical installment/lock evidence,
receipt/provenance policy, unresolved waitlist/deduplication dispositions,
canonical enrollment/application and atomic Billing persistence, and per-entity
source-to-V2 reconciliation. This plan cannot authorize production cutover.

## Bounds, privacy and exit behavior

Plan and each prerequisite review are bounded to 2 MiB, normalized evidence to
16 MiB, and each base64 signature input to 256 bytes. Existing source bounds and
10,000-student/20,000-ledger limits still apply. JSON rejects unknown, duplicate,
case-aliased and trailing fields. The composite runtime has a 60-second overall
deadline with the existing stricter nested query/preflight bounds.

Audit references use the restricted 1–128-character `._/-`/alphanumeric grammar.
Raw evidence, dates, identities, reference IDs and review files stay in restricted
audit storage, not Git or public APIs. Reports/diagnostics contain only fixed
errors, run ID and aggregate counters. Invalid artifacts exit nonzero before
a report; runtime failures return a blocked aggregate report and exit nonzero.
Success including explicit holds exits zero, not full-migration readiness.

## Verification

Domain/contract tests cover exact prerequisite binding, trust/expiry/metadata,
obligation amounts/dates, complete allocation coverage, duplicate/wrong-owner
allocations, held candidate payments, wrong-payer deposits and overpayment.
The actual compiled CLI runs after real Identity and catalogue imports against
both generic CI and real pinned V1 SQL fixtures. PostgreSQL-enforced read-only
URLs, per-invocation fingerprints and stdout/stderr privacy checks cover replay,
tampering, revoked authority, explicit deposit holds/allocations and overpayment.
