# MIG-004 signed payment-evidence preflight — verification record

Parent tasks MIG-004 and MIG-003 remain In Progress. This increment validates
complete signed normalized financial evidence without operational writes.

## Implemented

- Added `import-v1 validate-financial-evidence REVIEW.json SIGNATURE.base64 EVIDENCE.json`.
- Bound the exact evidence bytes and six-view source checksum/count to a trusted
  Ed25519 review, reviewed timestamp, expiry, actor and isolated target.
- Required one matching evidence row per ledger payment: exact reference,
  integer NGN amount, normalized payer and gateway; Paystack success/unique
  provider ID or explicitly approved manual evidence; settlement before cutover.
- Rejected source financial discrepancies; retained installment-lock evidence
  obligations rather than interpreting the payment review as full reconciliation.
- Checked current Identity migration and Billing payment permissions read-only.
- Emitted aggregate-only results and static errors; never exposed personal
  source rows, provider references, receipt locations or database errors.

## Local verification

- `make check` passed: formatting, vet, OpenAPI validation, all tests and builds.
- `make test-integration` passed against local PostgreSQL 5435/Redis 6380 with
  the race detector, including the new compiled CLI lifecycle.
- The focused race-enabled CLI test passed against the generic CI fixture.
- The same compiled CLI test passed against real SQL materialized from V1 commit
  `8bcdc5248d998eeca681d3adf424e8693ebc5c7b`, pinned clean migration version 32.
- Both connections used PostgreSQL-enforced read-only URLs. Every invocation
  compared source and relevant target fingerprints, proving no changes.
- Tested mixed provider/manual evidence, replay, artifact tampering, duplicate
  and missing rows, provider-ID reuse, mismatch of amount/email/currency,
  failed provider/manual status, post-cutover evidence, stale source checksum,
  refreshed-but-inconsistent source totals, current permission revocation,
  actor suspension, retained installment requirements and output privacy.
- Unit/contract tests additionally covered exact-byte signature/hash binding,
  expiry/timing, untrusted keys, JSON ambiguity/unknown fields, bounds, zero
  timestamps, invalid references and redacted formatting.

## Scope limits

No schema or HTTP surface changed. No V1 repository changes. No actual customer
payment data imported or payment-provider API called. Provider authenticity and
receipt provenance are attested by the authorized reviewer, not independently
authenticated by this tool. Original evidence remains in restricted audit
storage. External-authenticity, reviewed-tuition, target-comparison,
financial-reconciliation, target-written and full-migration flags remain false.

Reviewed tuition/obligations/installments, deduplication dispositions, historical
financial persistence and per-entity V2 comparisons remain pending. This
verification record is not a cutover approval.

See [operator contract](../financial-evidence-review.md).
