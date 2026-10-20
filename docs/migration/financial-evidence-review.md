# Signed financial payment-evidence preflight

Version 2 adds required explicit fee evidence; see [fee contract](financial-fee-evidence.md).
Version 3 composes a signed [duplicate-reference review](financial-reference-review.md)
and validates only selected economic payment rows. Version 4 additionally binds
the exact source evidence artifacts and fee artifacts to each selected row;
earlier versions remain unchanged and cannot claim those artifact bindings.

```sh
go run ./cmd/import-v1 validate-financial-evidence REVIEW.json SIGNATURE.base64 EVIDENCE.json
```

This MIG-004 preflight binds separately reviewed payment evidence to the exact V1
financial snapshot. Versions 1 and 2 validate one evidence row per student
payment or waitlist transaction. Version 3 requires the exact signed reference
review to be embedded in the evidence document and includes rows only for
payments selected by that review. It checks the reviewer's current
Identity/Billing authority.
Both database connections are read-only. It does not import payments, approve
enrollment, call Paystack, independently authenticate receipts, or reconcile V2
financial entities. MIG-003 and MIG-004 remain In Progress.

## Evidence preparation and trust

1. Run [source reconciliation](financial-source-reconciliation.md) on the pinned
   clean V1 version-32 snapshot. Resolve all discrepancies except the explicit
   manual-evidence and installment-lock requirements.
2. Obtain authentic Paystack success evidence and approved manual-payment records
   through the authorized finance review process. Preserve the original exports,
   receipts, approver identities and provenance in restricted audit storage.
   Do not derive supposed provider evidence merely by copying V1 ledger values.
3. Prepare the normalized document below. The signed review attests the reviewer's
   approval of its provenance and mapping. `evidence_ref` is an opaque audit-store
   reference (1–128 characters from letters, digits, `._/-`), not a path this tool
   opens. Use no personal data or secrets in that reference.
4. Hash the **exact bytes** of the evidence document; include that SHA-256 and the
   source report's row count/checksum in the review. Sign the exact review bytes
   using the existing trusted Ed25519 review-key process. No automatic signing
   or approval is performed by this command.
5. Configure `KYBERN_V1_DATABASE_URL`, `KYBERN_IMPORT_DATABASE_URL` and
   `KYBERN_IMPORT_REVIEW_KEY` (base64 trusted public key). Use a migrated isolated
   `kybern_rehearsal_*` or `kybern_test_*` target; production targets are rejected.
   Execute the command and retain artifacts and aggregate output privately.

The normalized evidence contract is independent of any provider export format;
this implementation is not a Paystack export parser or live API verifier.
`external_authenticity_verified` stays false. Authenticity remains the finance
reviewer's responsibility and a prerequisite for production reconciliation.

## Normalized evidence contract

```json
{
  "version": 1,
  "scope": "normalized_legacy_payment_evidence",
  "rows": [
    {
      "source_table": "payment_history",
      "source_id": "1",
      "kind": "paystack",
      "reference": "example-payment-reference",
      "amount_minor": 10000,
      "currency": "NGN",
      "payer_email": "student@example.test",
      "settled_at": "2026-09-01T12:00:00Z",
      "status": "success",
      "provider_transaction_id": "example-provider-transaction-id",
      "evidence_ref": "finance/review-001"
    }
  ]
}
```

This illustrative row is not a runnable approval. For versions 1–3, supply
every selected source ledger row exactly once. Version 4 uses the same selection
rules as version 3 and requires an artifact digest and restricted record locator
for both the payment evidence and its fee evidence on each selected row. Supply
the SHA-256 of the exact original restricted artifact bytes; do not hash a
reformatted copy. Earlier versions reject these new fields rather than silently
upgrading existing signed reviews. Source table must be `payment_history`
(canonical positive decimal source ID) or `waitlist_transactions` (source UUID).
Each row must match the source's exact reference, gateway, integer amount and
normalized payer email.
V1 amounts and evidence `amount_minor` are NGN kobo, with no float conversion,
rounding, scaling or guessed currency.

Paystack rows require status `success` and a unique, nonempty visible-ASCII
provider transaction ID of at most 128 characters, across both ledgers. Manual
rows use kind `manual`, status `approved`, and omit `provider_transaction_id`.
Waitlist transactions use Paystack under the pinned V1 contract. Missing, extra,
duplicate, mismatched, failed/pending or post-cutover evidence blocks validation.

Settlement and source creation timestamps must independently be nonzero and no
later than cutover. They need not equal: webhook/ledger creation can lag provider
settlement. This is not a temporal correlation or provider authenticity proof.

### Version 3: signed duplicate-reference selection

Version 3 embeds the exact signed reference-review object and its signature in
the evidence document. It keeps a row for every non-duplicate payment and every
member of a `distinct_payments` group, but includes only the signed canonical
row for a `same_payment` group. Rows from groups omitted in the review are
excluded and held by default. The evidence-review JSON binds both the evidence
bytes and the exact embedded review bytes:

```json
{
  "version": 3,
  "scope": "normalized_legacy_payment_evidence",
  "reference_review": "base64-of-exact-signed-review-json-bytes",
  "reference_signature": "base64-ed25519-signature",
  "rows": []
}
```

Add `reference_review_sha256` to the signed evidence-review config. It is the
lowercase SHA-256 of the exact review bytes after base64 decoding
`reference_review`; the ordinary `evidence_sha256` hashes the full document,
including both base64 artifacts.
Both signatures must verify with the same trusted key and both reviews must
bind the same source snapshot, cutover, actor and databases. The evidence
review must be later than the reference review. Use plan review version 4 to
cover exactly these selected rows; earlier plan versions cannot consume version
3 evidence.

Same-payment siblings remain in the immutable source and audit review but get no
allocation, receipt, installment payment or Billing transaction. A signed
disposition does not waive source-total discrepancies, unresolved application
ownership, duplicate provider transaction IDs, or other payment checks. It does
not authenticate external payment evidence.

### Version 4: original evidence artifact bindings

Version 4 preserves version 3 duplicate selection and adds four required fields
to each selected row:

- `evidence_sha256`: lowercase SHA-256 of the exact original Paystack export/
  transaction evidence or manual-payment approval artifact bytes.
- `evidence_record_ref`: safe opaque locator for the specific payment record
  within that artifact.
- `fee_evidence_sha256`: lowercase SHA-256 of the exact fee evidence artifact
  bytes. It may be the same artifact as the payment evidence where that original
  export contains both gross amount and fee.
- `fee_record_ref`: safe opaque locator for the fee record in that artifact.

`evidence_ref` and `fee_evidence_ref` remain the restricted audit-store
locators. The reviewer signs the evidence document, which binds both artifact
hashes/record locators and the selected row to the pinned V1 snapshot. Plan
version 5 is required to consume evidence version 4; v4 remains paired with
evidence v3. Older signed contracts cannot consume newer evidence implicitly.

Before signing, an authorized finance reviewer should retrieve each artifact
from the restricted audit store, recompute the digest over the exact stored
bytes, and confirm the opaque record locator identifies the transaction or fee
record used in the normalized row. Do not commit source exports, receipts,
manual approval records, their hashes, or record locators to a public repository
or issue. The hashes and locators belong in the restricted signed evidence
bundle only.

The `validate-financial-evidence` preflight does not retrieve or parse the
referenced artifacts, call Paystack, validate provider signatures, or
independently establish manual approver authority. The finance reviewer must
verify the restricted artifact bytes and
record locator before signing. This is immutable provenance binding, not proof
of real-world origin, so `external_authenticity_verified` remains false.

Use [original artifact integrity verification](financial-artifact-integrity.md)
to check that a private local bundle's actual bytes match these signed hashes.
That separate command preserves the same external-authenticity limitation.

## Signed review contract

The review embeds the standard migration `Config`:

- `version: 1`, `scope: "financial_payment_evidence_review"`; no batching/apply.
- UUID `run_id`, `namespace`, and `actor_id`.
- Pinned `source_commit: "8bcdc5248d998eeca681d3adf424e8693ebc5c7b"` and
  `migration_tree: "7963bd08d15a4603fd9a97c52ca65ae7fdfd3f30"`.
- Exact `source_database` and isolated `target_database`, distinct from each other.
- Past RFC3339 `cutover_at`; `reviewed_at` strictly after cutover and no later
  than now; future `expires_at` strictly after review.
- `source_rows`: combined ledger count, 1–20,000; `source_sha256`: the lowercase
  64-character checksum from source reconciliation, covering all six source views.
- `evidence_sha256`: lowercase 64-character SHA-256 of the exact evidence bytes.

Both documents reject unknown fields, duplicate keys (including case aliases),
trailing JSON and invalid types. Review is bounded to 2 MiB, evidence to 16 MiB,
signature input to 256 bytes. The signature file holds the base64 Ed25519
signature of the exact review bytes, and the key comes only from trusted config.
After signature verification, Identity normalizes evidence email for comparison;
the signature's hash still binds its original spelling and bytes.

Target schema/name and actor account status are checked using current Identity
authorization. The actor needs both `identity.legacy_import.apply` and
`billing.payment.record`, even for an all-Paystack review. Revoked or suspended
actors cannot reuse an earlier signature. Source extraction uses its bounded
repeatable-read/read-only snapshot; target authorization uses a separate
repeatable-read/read-only transaction. No cross-database atomicity is claimed.

## Reports, exit behavior and remaining work

Success reports `status: "payment_evidence_validated_read_only"`, Paystack/manual
counts and `payment_evidence_validated: true`. Version 4 also reports selected
payment/fee artifact-binding counts and
`selected_evidence_artifacts_bound: true`. That flag means the signed hashes and
record locators are present and well-formed for each selected row; it does not
mean the CLI fetched or independently verified the artifacts. Payment-evidence
validation means matching of signed normalized evidence to the reviewed
snapshot, not provider verification, stored financial approval, or migration
completion. Source mismatches, revoked
permissions and other validation failures exit nonzero; operational failures
emit a `blocked` aggregate report. Invalid artifacts exit nonzero before a report.

`installment_evidence_required` retains outstanding V1 payment-lock requirements;
this payment-evidence review cannot waive them or fabricate an installment.
`external_authenticity_verified`, `reviewed_tuition_verified`, `target_compared`,
`financially_reconciled`, `target_written`, and `full_migration_complete` remain
false. No raw rows, payer emails, references, provider IDs or receipt locations
appear in reports/diagnostics. Monetary/evidence artifacts remain restricted
administrator data, not public API responses.

Remaining MIG-004 work includes independent verification of original provider
and manual evidence, broader per-entity source-to-V2 comparisons, and a complete
financial reconciliation report. This preflight alone cannot satisfy
enrollment persistence's financial prerequisite.

## Verification

Domain tests cover complete Paystack/manual evidence, missing/extra/duplicate
rows, amount/currency/payer/reference/source mismatch, provider-ID reuse, failed
status, future/zero timestamps, approval requirements, source discrepancies and
redacted formatting. Signature-contract tests cover tampering, exact-byte hash
binding, expiry/timing, bounds, duplicate/unknown JSON fields and trusted keys.

The actual compiled command runs against local PostgreSQL with both generic CI
fixtures and the exact pinned V1 SQL. Every invocation fingerprints the selected
source and relevant target tables and uses PostgreSQL-enforced read-only URLs.
Tests verify counts, replay, mixed provider/manual payments, tampering, source
drift, refreshed-but-inconsistent source, current permission revocation,
suspension, retained installment obligations and aggregate-only diagnostics.
