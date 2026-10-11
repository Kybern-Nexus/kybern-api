# Signed financial duplicate-reference review

```sh
go run ./cmd/import-v1 validate-financial-reference-review REVIEW.json SIGNATURE.base64
```

This read-only MIG-004 increment records finance-reviewed dispositions for
duplicate references across the V1 `payment_history` and
`waitlist_transactions` ledgers. The signed review binds decisions to the exact
financial source checksum, row count, database, cutover, actor and expiry. It
checks that every declared group and member exactly matches the pinned source
snapshot. Groups omitted from the signed review remain held by default.

## Signed review contract

The review uses the standard migration `Config`, with
`scope: "financial_reference_deduplication_review"`, version 1 and no batching.
`source_rows` and `source_sha256` must match the current financial source
reconciliation snapshot. Sign the exact JSON bytes using the existing trusted
Ed25519 review key. Use a rehearsal target, not production. The actor must have
current `identity.legacy_import.apply` and `billing.payment.record` permissions.

Each entry in `groups` contains:

- `reference_sha256`: lowercase SHA-256 of the exact UTF-8 reference in the
  source. The reference itself is not printed by the tool.
- `members`: the complete set of `{source_table, source_id, evidence_ref}` rows
  in that repeated-reference group. Tables are `payment_history` or
  `waitlist_transactions`; source IDs use their canonical pinned representation.
- `evidence_ref`: an opaque restricted-audit reference supporting the group
  decision, not a path that the tool opens.
- `disposition`: either `same_payment` or `distinct_payments`.

For `same_payment`, choose exactly one member as `canonical`, and use the same
evidence reference for the group, canonical and all members. The source rows
must have the same exact amount, normalized payer email and gateway. The
canonical row is the only row selected for possible retention; sibling rows
remain source evidence and are held/excluded from any later import. No row is
deleted or rewritten.

For `distinct_payments`, omit `canonical` and give every member a distinct
evidence reference. This records a human-reviewed claim that the repeated
reference represents independent transactions; later payment-evidence review
must still validate each row and independent provider/manual evidence. This
command does not inspect external evidence or prove that claim independently.

Do not resolve a group by matching email alone, by choosing the first row, or by
copying ledger values into evidence. If the reviewer cannot support one of the
two dispositions, leave the group out of `groups`; it remains held.

## Output and limits

The report includes only source/review checksums and aggregate counts for
duplicate groups reviewed as same-payment or distinct, groups/rows still held,
and unrelated source discrepancies. It does not print references, source IDs,
emails, provider transaction IDs or evidence references. Both source and target
connections are read-only repeatable-read transactions. Source fingerprinting
and current actor permission/expiry checks repeat on every invocation.

This report remains a read-only disposition preflight, not an activation or
import authorization. To consume its decisions downstream, embed the exact
signed review and signature in a version-3 payment-evidence document and bind
its exact JSON hash in the evidence-review signature. See
[financial-evidence-review.md](financial-evidence-review.md) and
[financial-plan-review.md](financial-plan-review.md). Versions 1 and 2 do not
inherit these decisions and continue to block duplicate references. The signed
review does not waive unrelated ledger totals, application ownership or
provider-evidence requirements.
`payment_evidence_validated`, `external_authenticity_verified`,
`target_compared`, `financially_reconciled`, `target_written` and
`full_migration_complete` remain false. No database migration or HTTP/OpenAPI
change is required.
