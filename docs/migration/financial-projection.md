# Read-only native Billing projection

MIG-003 increment following merged PR #203. `preview-financial-projection` accepts
the same eleven artifacts as `validate-financial-write-intent`, verifies the same
trusted signatures and fresh read-only prerequisites, then reconstructs native
Billing payment/collection/receipt/installment candidates in memory. It never
invokes persistence or grants access. Clean target pin remains 43.

```sh
go run ./cmd/import-v1 preview-financial-projection \
  INTENT.json INTENT_SIGNATURE.base64 \
  ENROLLMENT.json ENROLLMENT_SIGNATURE.base64 \
  PLAN.json PLAN_SIGNATURE.base64 \
  PAYMENT_REVIEW.json PAYMENT_SIGNATURE.base64 EVIDENCE.json \
  TUITION_REVIEW.json TUITION_SIGNATURE.base64
```

Use the existing independently configured trusted review key and read-only source/
isolated target URLs. Existing file/query bounds and an overall 60-second deadline
remain. The source is inspected again and its full fingerprint checked before
domain financial/evidence/tuition/installment/receipt validation is repeated.
Separate snapshots are not a future write lease or cross-database atomic proof.

## Versioned transformation policy

Only explicitly proposed students are materialized. Holds remain accounted for,
not silently discarded or promoted; all-held bundles may yield zero graphs.
Payment evidence must be version 2 with explicit fees for every collection. Old
version-1 unknown fees cannot become native zero fees. Native constructors and
the existing full-payment/installment graph validators enforce all relationships.
Gross allocations do not subtract provider fees. Explicit historical uneven
installment amounts, due/paid/overdue dates, activation and completion are retained;
no live activation event is invented. Overdue locks remain reviewed prerequisites,
but this projection does not create the corresponding Academy lock.

IDs are UUIDv5 using the signed namespace and UTF-8 bytes:
`kybern-v1/academy-financial/<kind>/v1 + NUL + source_database + NUL + table + NUL + source_id`.
Kinds are `application`, `payment`, `transaction`, `allocation`, `receipt`,
`installment-plan` and `installment`. Application/payment/plan use `students` and
the source student UUID. Collections use the original payment source table/ID.
Installments use `students` and `<student UUID>/<canonical sequence integer>`.
Run IDs, review digests/expiry and preview time are not row identities. This is
not a mapping or journal write. The reserved application subject ID is not proof
that an Academy application exists, is eligible, or has correct lifecycle data.

Collections are ordered by settlement time, with native transaction ID as an
equal-time tie-breaker matching Billing's existing validator. Native obligation
creation uses the signed obligation time. Historical ledger transaction creation,
success and allocation use the reviewed settlement instant—not a claim that the
source webhook or original checkout was created at that instant. The native
channel is explicitly `legacy_import`, not a recovered card/bank channel.
Paystack provider identities/references are preserved. A manual collection has no
external provider ID in source evidence; its native local identifier is explicitly
`legacy-import:<stable transaction UUID>`, never presented as a recovered provider
identity or manual audit record.

Plan/row creation uses the signed obligation time as the reconstructed ledger
basis, not a newly inferred original V1 plan creation date. Their update time is
the latest ledger settlement/overdue evidence. The signed cutoff is the original
installment snapshot time. No schedule is silently re-split with live terms.
Historical timestamps mapped into native fields, including the signed cutoff,
must be representable at PostgreSQL microsecond precision; they are rejected,
not rounded. Fixture cutoffs are explicitly created at that
precision before signing.

Historical receipt numbers/issuance times are preserved. Reviewed reissues use
the explicit materialization time; during **preview** this time is provisional
and no receipt is issued. Actual apply must rebuild at its real issuance time
and record the actual inserted graph in immutable provenance. Stable receipt
IDs/numbers do not authorize reusing a previous preview timestamp or adopting a
matching live receipt. The signed proposal digest remains an artifact binding,
not a native graph digest, write approval or replay receipt.

## Output and remaining boundary

Success reports `financial_projection_validated_read_only`, original intent
aggregates, `payment_graphs`, `installment_graphs`, `collections` and
`projection_validated`. No native records, IDs, financial amounts, provider/receipt
references or audit locators are emitted. Apply/write/full-completion flags remain
false. Errors remain content-free and formatted candidate content is redacted.

This adds the Billing half of transformation. It does not implement Academy
application/profile/enrollment/lifecycle transformation, student roles, dedicated
write permission, coherent transactional source/destination checks, mapping/
immutable-journal/replay composition or full source-to-V2 reconciliation. Future
apply authority must explicitly bind its transformation policy and actual graph
provenance. MIG-003/MIG-004 remain In Progress; this command cannot complete them.
