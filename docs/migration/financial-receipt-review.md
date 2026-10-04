# Historical receipt and reissue preflight

Use the seven-file `validate-financial-plan` signed bundle described in
[financial-plan-review.md](financial-plan-review.md). Explicitly review and
re-sign the **plan as version 3**; prerequisite payment and tuition reviews stay
version 1. Complete installment decisions from [version 2](financial-installment-review.md)
remain required. Versions 1 and 2 cannot carry receipt decisions or gain receipt
approval automatically.

This is proposal validation only. No receipts are created or sent, no operational
financial/enrollment data is imported and no source-to-target financial equivalence
is claimed. MIG-003 and MIG-004 remain In Progress.

## Exact transaction coverage

Add `receipt_decisions` with one decision for **every** reviewed source ledger
transaction: `source_table` (`payment_history` or `waitlist_transactions`), original
`source_id`, `disposition`, and opaque `evidence_ref`. Duplicate, missing and extra
transactions are blocked. Non-held receipt amount and NGN currency must exactly
match the corresponding successful/approved payment evidence. The whole original
transaction amount is receipted, not a balance or aggregate total.

### Original historical receipt

```json
{
  "source_table": "payment_history", "source_id": "1",
  "disposition": "historical", "number": "KYBERN-2025-001",
  "amount_minor": 10000000, "currency": "NGN",
  "issued_at": "2025-01-01T12:00:00Z",
  "evidence_ref": "finance/original-receipt-001"
}
```

The authorized reviewer must retain evidence of the original number and date;
V1 ledger settlement alone does not establish an original receipt. Date must be
nonzero, no earlier than verified settlement and no later than cutover. Numbers
follow existing V2 rules: 8..64 uppercase letters/digits separated by single
internal hyphens. `MIG-` is reserved for new migration reissues. Historical numbers
that cannot be represented must be held for explicit policy/schema review.

### Explicit new reissue

```json
{
  "source_table": "payment_history", "source_id": "1",
  "disposition": "reissue", "number": "<stable MIG- number>",
  "amount_minor": 10000000, "currency": "NGN",
  "evidence_ref": "finance/approved-reissue-001"
}
```

A missing original receipt is **not automatically reissued**. The human reviewer
explicitly approves this new Kybern receipt. `issued_at` must be absent: the later
persistence adapter must use actual issuance/import time, not settlement time,
cutover, approval time or a backdated guess. This preflight does not issue it.

Generate `number` using Billing's `LegacyReissueReceiptNumber(sourceDatabase,
paymentEvidence)`: `MIG-` followed by uppercase hex of the first 28 bytes of SHA-256
of `sourceDatabase + NUL + sourceTable + NUL + sourceID + NUL + originalReference`.
It is 60 characters, bound to reviewed source identity, stable across runs and
namespaces, and contains no readable payer email/reference. It is a new Kybern
identifier, not a provider or V1 receipt number. Invalid or arbitrary reissue
numbers are rejected. Later persistence must preserve this identity with durable
provenance/replay records; this does not certify issuance or delivery.

### Holds

```json
{
  "source_table": "waitlist_transactions", "source_id": "<original UUID>",
  "disposition": "hold", "hold_reason": "payment_allocation_held",
  "evidence_ref": "finance/unresolved-payment-001"
}
```

No number, amount, currency or issue date accompanies a hold. A held payment
allocation must have a held receipt with `payment_allocation_held`; it cannot
create a receipt against an unresolved obligation. For an allocated payment,
allowed holds are `receipt_evidence_missing` or `receipt_reissue_review_required`.
Holds account for uncertainty and never authorize discarded funds or fabricated
documents.

## Target checks, reports and limits

Numbers must be unique across the proposed non-held receipts. Billing also checks
the current isolated target's immutable receipts read-only; existing number
collisions block this fresh proposal, even if a caller says they are equivalent.
Adapter-owned proof/replay and full entity reconciliation remain later work.

All signed bounds, strict JSON, exact prerequisite digests, source/actor/target
matching, expiry, current authority, imported provenance, historical tuition,
allocation and installment checks still apply. Target receipt collision checks
run in a bounded repeatable-read/read-only transaction with fresh actor/target
checks. These are separate transactions, not an atomic cross-database snapshot
or durable write lease; later persistence must revalidate state and uniqueness.

`receipt_review_validated` indicates complete proposal validation. Counts report
`historical_receipts`, `proposed_receipt_reissues` and `held_receipts` only.
`receipts_verified` additionally requires no receipt holds and complete installment
verification (no student/payment/schedule holds, at least one obligation).
This means proposal compatibility, not independently authenticated evidence,
actual receipt issuance or successful email delivery. All success flags are
published only after the final expiry check. Original evidence authenticity
remains the authorized reviewer's duty.

Output contains no receipt numbers, source IDs, payer data, issue dates or evidence
paths. External authenticity, target comparison, financial reconciliation, target
writes and full migration completion stay false. No schema, HTTP or frontend changes.
