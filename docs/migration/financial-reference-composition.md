# Composing signed duplicate-reference decisions into financial import

This increment composes the finance-reviewed dispositions described in
[financial-reference-review.md](financial-reference-review.md) into the
payment-evidence and financial-plan preflights. This is not a standalone
authorization and does not change source data.

The signed duplicate-reference review is a decision artifact, not a reusable
boolean or an operator's prior command output. Every evidence, plan, projection
and apply invocation that relies on a disposition must re-verify the exact
review signature, source snapshot, current reviewer permission and expiry.

## Required semantics

- An omitted or stale group is held. It cannot contribute to a payment balance,
  receipt, installment threshold, or target graph.
- `same_payment` selects the explicitly named canonical source row. The
  remaining rows stay visible in source evidence and audit counts, but are
  aliases: they must not create a second transaction, allocation, receipt, or
  installment payment.
- `distinct_payments` keeps all members eligible, but only after each has its
  own evidence reference and independent payment evidence. A repeated provider
  transaction ID cannot be made valid merely by this disposition.
- A disposition does not authenticate external evidence. It cannot override
  amount, payer, gateway, settlement, cutover, target permission, or source
  fingerprint checks.
- Source ledgers are immutable. Alias exclusion is a projection decision, not
  deletion or source rewriting.

## Composition boundary

The versioned implementation carries the exact signed reference review and
signature inside payment-evidence version 3; the evidence-review signature
binds both the evidence document and the exact embedded review bytes. The
review must share its trusted key and source snapshot with the evidence review,
and must have been reviewed earlier. Versions 1 and 2 are unchanged and still
reject duplicate references.

For `same_payment`, the signed canonical row is the only duplicate-group row
included in payment evidence. Siblings remain in the immutable source and
signed group membership but are excluded from allocations, receipts,
installment paid amounts and Billing transactions. For `distinct_payments`, all
members remain selected and each requires separate evidence references and
independent payment evidence. An omitted group is held: none of its members is
selected. Non-duplicate rows remain required in evidence. Financial-plan
version 4 covers exactly the rows selected by the signed evidence document.
The exact evidence/review hashes continue through write-intent, projection and
apply preflights; those paths revalidate snapshot, signature, permissions,
expiry and member set before using selected rows.

Reports distinguish duplicate groups, same-payment and distinct-payment
decisions, held groups/rows, and excluded aliases using aggregate counts only.
They do not print raw references, source IDs or personal data.

## Revalidation and tests

Evidence and plan unit tests cover signed-review binding, exact member
selection, evidence-reference binding, held groups and selected-row coverage.
PostgreSQL CLI integration tests cover the evidence and full plan/write-intent/
apply lifecycle with a same-payment alias, verify that the alias creates no
extra Billing transaction, and check that source and target state are unchanged
by read-only validation. The full race-enabled integration suite passes against
the local PostgreSQL/Redis services. Distinct-payment groups still depend on
independent reviewed evidence; the signed decision alone does not authenticate
provider records. Unrelated source discrepancies and paid-application
ambiguities remain blocking. No migration or OpenAPI change was needed.

See [increment verification evidence](evidence/mig-004-financial-reference-composition.md).
