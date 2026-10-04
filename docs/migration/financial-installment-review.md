# Historical installment and payment-lock preflight

Use the existing `validate-financial-plan` command and seven-file signed bundle
documented in [financial-plan-review.md](financial-plan-review.md). The plan must
be explicitly re-reviewed and re-signed as **version 2**; payment and tuition
prerequisite reviews remain version 1. Old plans still validate only their old
scope and cannot carry installment decisions or claim installment verification.

This is a read-only financial migration check, not a new student billing API,
live installment creation request, or enrollment import. It never writes plans,
locks, receipts, payments, events, role grants or notifications. Both parent
issues MIG-003 and MIG-004 remain In Progress.

## Decisions and reviewed evidence

Add `installment_decisions` with exactly one entry per obligation, no duplicate
or unknown student. Each has `source_student_id`, opaque `evidence_ref`, and
`disposition`:

- `full_payment`: no plan or hold reason. The obligation must be entirely unpaid
  or entirely paid, with no source payment lock. A partial balance cannot be
  silently relabeled as a full-payment purchase.
- `installments`: supply `plan`, no hold reason. Historical terms and dates come
  from authorized human-reviewed agreements and settlement evidence, not today's
  catalogue or assumptions based on a student's status.
- `hold`: no plan. `hold_reason` is `schedule_evidence_missing`,
  `historical_terms_incompatible`, or `lock_evidence_missing`. This accounts for
  uncertainty but grants no approval to write, discard, or waive a balance/lock.

Illustrative plan fragment (not Kybern pricing policy):

```json
{
  "source_student_id": "<reviewed V1 student UUID>",
  "disposition": "installments",
  "evidence_ref": "finance/historical-agreement-001",
  "plan": {
    "initial_amount_minor": 10000000,
    "interval_days": 30,
    "grace_days": 3,
    "cohort_starts_at": "2026-01-01T12:00:00Z",
    "activated_at": "2026-01-01T12:00:00Z",
    "installments": [
      {"sequence": 1, "amount_due_minor": 10000000,
       "due_at": "2026-01-01T12:00:00Z", "paid_at": "2026-01-01T12:00:00Z"},
      {"sequence": 2, "amount_due_minor": 10000000,
       "due_at": "2026-01-31T12:00:00Z"}
    ]
  }
}
```

All amounts are positive integer NGN kobo. Rows are ordered, consecutive sequences
1..count with 2..12 installments; their overflow-safe sum equals the historical
obligation. First amount equals initial amount, which is below the total. Uneven
historical amounts can be explicitly preserved; the validator does not apply
today's equal-split constructor. Interval is 7..90 days and grace is 0..30 days,
matching existing V2 term constraints. Non-representable historic agreements must
be held for policy/schema review, never silently rewritten.

## Lifecycle and lock compatibility

The verified, explicitly allocated whole transactions are sorted by settlement
time. `activated_at` equals the first cumulative crossing of the initial amount;
`completed_at` equals the first crossing of the full obligation. An installment's
`paid_at` equals its cumulative amount crossing. Equal settlement timestamps give
the same threshold instant; no source row order is invented. No crossing means
the corresponding date must be absent.

Pending (initial threshold not reached) plans have no due/paid/overdue dates and
no lock. Once activated, the first due date equals activation; later due dates
must match the V2 calendar-day schedule anchored at the later of reviewed
historical cohort start and activation. Future due dates are valid. Activation,
completion, paid, overdue and lock evidence cannot be after cutover. The historical
cohort anchor is explicitly reviewed; this check does not equate it to a possibly
edited current catalogue date.

An unpaid installment beyond due + grace requires an explicit `overdue_at`
strictly **after** the boundary, matching the live worker. A paid installment may
retain historical overdue evidence, but it must not be after its settlement.
Any currently unpaid overdue row requires `plan.lock`:

```json
{"sequence": 2, "locked_at": "2026-02-04T12:00:00Z",
 "evidence_ref": "finance/historical-lock-001"}
```

The lock must identify an unpaid overdue row, be no earlier than its overdue
time and no later than cutover. V1 billing must say `payment_locked`. A source
payment lock without such a row, or an overdue plan with `good_standing`, is
blocked rather than automatically repaired. Only the current active lock is
proposed; historical lock releases/event IDs remain later persistence evidence.
Academy manual suspension is a separate enrollment concern, not a payment lock.

## Reports and limitations

Version 2 sets `installment_review_validated` only after complete validation.
It reports aggregate full-payment/plan/pending/active/paid/overdue/lock/hold counts.
`installments_verified` additionally requires no held installment decisions,
students or payments and at least one obligation. This refers to reviewed
proposal compatibility, not imported rows or independently authenticated evidence.
`installment_evidence_required` remains the observed source requirement count;
it is not erased by a proposal.

Provider/contract/receipt authenticity remains the authorized reviewer's duty.
Existing bounded strict JSON/signatures, exact prerequisite hashes, expiry,
source/target/actor matching, current authority and destination checks all apply.
Every runtime invocation rechecks the source; a prior report is not a write lease.
Output contains no per-student dates, identities, references or evidence paths.
Receipt verification, target comparison, financial reconciliation, target writes
and full migration completion remain false. No schema or HTTP contract changes.
