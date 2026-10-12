# Explicit historical payment-fee evidence

MIG-003 prerequisite after merged PR #202. V1's payment ledgers do not supply
gateway fees. A missing fee must never become a zero-fee native transaction.
This increment extends **read-only evidence review**, not financial apply.
Evidence version 4 preserves explicit fee evidence and binds the original
payment/fee artifact hashes; see [artifact binding](financial-evidence-review.md#version-4-original-evidence-artifact-bindings).
Schema pin remains 43; MIG-003/MIG-004 remain In Progress.

Use the existing `validate-financial-evidence` command. Its signed review and
hash-bound normalized evidence document use the same version. Version 2 adds
explicit fee evidence; version 3 composes the signed duplicate-reference
review; version 4 additionally binds the original payment and fee artifacts by
hash and record locator. Scopes, bounded files, trusted Ed25519 key, source
fingerprint, actor authority, target policy, expiry and privacy rules remain
unchanged. Evidence is still
human-reviewed normalized provider/manual evidence, not an authenticated export
fetched by this tool.

Each row now requires:

```json
{
  "fee_minor": 150,
  "fee_evidence_ref": "finance/restricted-provider-fee-001"
}
```

Include these fields alongside the existing payment fields, not as a standalone
document. `fee_minor` is an exact integer number of NGN kobo, in the payment's
currency, between zero and the gross `amount_minor`, inclusive. It is not a
percentage, naira value, total balance adjustment or floating-point value.
The fee reference is a restricted opaque audit locator using the same safe
syntax as existing evidence references. Do not put emails, URLs or raw export
contents in it. Store the underlying evidence outside Git in restricted audit
storage. A Paystack export/transaction verification record can establish a
provider fee; manual collections also need an explicit reviewed fee (including
zero if evidenced). Never assume that every manual collection is fee-free.

Missing/null fees, missing/invalid audit references, negative/over-gross fees,
fractional/string/overflow integers, duplicate/case-aliased/unknown JSON fields
and mismatched document/review versions are rejected. Every source payment is
still represented exactly once, including held allocations and waitlist
payments. This contract does not introduce partial fee coverage or silently
drop an unresolved source collection.

Version 1 remains valid for its original read-only checks. It explicitly rejects
the new fields, even null fields, and reports all payment fees as **unknown**.
It cannot be silently upgraded to version 2, nor used later to default native
fees to zero. Renew the payment review over exact new evidence bytes; renew the
financial plan because it binds the payment review's exact hash; renew the
separately signed intent because it binds the financial plan's exact hash.
Old signatures remain bound to old bytes.

Successful reports add aggregate `payment_fees_reviewed`, `payment_fees_unknown`
and `fee_evidence_validated`. The last flag means complete signed fee evidence
passed validation, not independent provider authenticity. Neither individual
fees, totals, references nor evidence paths are printed. Fees do not reduce
gross student allocations, installment thresholds or balances; later native
transactions must preserve fees separately for net-collection reporting.

Remaining: source-to-native graph transformation using explicit fees and actual
receipt reissue time, dedicated write permission, coherent transactional checks,
stable mappings and immutable journal/replay, student role policy, pending
applications and complete financial reconciliation. No apply is enabled here.
