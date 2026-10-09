# Separately signed financial write-proposal intent

MIG-003 boundary following merged PR #201. Existing financial/enrollment review
signatures authorize their read-only scope only; they are never silently upgraded
to write approvals. This increment verifies explicit proposed write intent and
rechecks its prerequisites **read-only**. It does not enable apply or production
cutover. MIG-003/MIG-004 remain In Progress; target stays clean schema 43.

```sh
go run ./cmd/import-v1 validate-financial-write-intent \
  INTENT.json INTENT_SIGNATURE.base64 \
  ENROLLMENT.json ENROLLMENT_SIGNATURE.base64 \
  PLAN.json PLAN_SIGNATURE.base64 \
  PAYMENT_REVIEW.json PAYMENT_SIGNATURE.base64 EVIDENCE.json \
  TUITION_REVIEW.json TUITION_SIGNATURE.base64
```

Use the existing independently configured `KYBERN_IMPORT_REVIEW_KEY`, source and
isolated target URLs. The eleven inputs retain 2 MiB review, 16 MiB normalized
evidence and 256-byte base64 signature bounds. JSON rejects unknown, duplicate,
case-aliased and trailing fields. All five signed reviews must use the same
trusted Ed25519 key. The command has a 60-second overall deadline and the existing
stricter nested query bounds. No signing key is accepted from an artifact.

## Intent contract

Use Config version 1 with scope `academy_financial_write_intent_review`, no batch
size, canonical run/namespace/actor IDs, pinned V1 commit/tree, past cutover,
distinct source/rehearsal target and future expiry. Config's financial source
rows/hash must exactly match the version-3 financial plan. Enrollment review
version 1 binds the independently inspected student rows/hash recorded by the
tuition prerequisite. Actor/source/target/revision/cutover agree across the bundle;
namespace agrees across intent, plan and enrollment review. Review time follows
both prerequisites and cutover, and precedes expiry/current time.

Add `reviewed_at`, `enrollment_review_sha256`, `financial_plan_sha256` and
`students`. File digests are lowercase SHA-256 of **exact signed bytes**, not
reconstructed JSON or signature files. Financial plan version 3 explicitly
reviews installments and receipt/reissue policy; versions 1/2 cannot authorize
proposals through this new scope. The financial plan already binds its payment,
normalized evidence and tuition prerequisite files.

Each enrolled source student has exactly one decision, including held students:

```json
{
  "source_student_id": "<reviewed source UUID>",
  "disposition": "propose_write",
  "proposal_sha256": "<computed decision-artifact binding>",
  "evidence_ref": "approval/reviewed-financial-proposal-001"
}
```

`propose_write` requires matching candidate user/course across enrollment/tuition,
an obligation, fully reviewed receipts for its allocations and a compatible
confirmed enrollment proposal: fully settled full-payment OR an installment
proposal with its initial threshold reached. Held receipt/schedule/enrollment
prerequisites and pending/sub-initial proposals cannot be promoted. Complete
source/financial chronology remains the runtime prerequisite validator's duty;
contract verification alone does not certify domain validity or authenticity.

Compute `proposal_sha256` with `FinancialWriteProposalDigest`: SHA-256 of
`kybern-v1/financial-write-proposal/v1 + NUL + enrollment_review_sha256 + NUL +
financial_plan_sha256 + NUL + source_student_id`, encoded as lowercase hex.
Changing any exact review bytes, including renewed prerequisite expiry, requires
a newly reviewed intent. This conservatively binds the entire proposal bundle.

This is **not** the native graph initial digest from domain persistence. Actual
new receipt issuance time cannot be known before import. Reissue approval binds
the policy/number, while the later importer must record actual issuance time and
the inserted graph digest separately. Neither digest proves external evidence
authenticity or grants replay/adoption authority.

A `hold` carries no proposal digest and uses `prerequisite_held`,
`lifecycle_evidence_pending`, `pending_application_unsupported` or
`write_review_pending` with a restricted opaque evidence reference. Holds account
for unresolved records; they do not discard funds, waive restrictions or silently
reduce a candidate's imported balance.

## Runtime, privacy and boundaries

Every invocation reruns the existing financial plan and enrollment preflights:
fresh pinned source fingerprints, imported Identity/catalogue mapping provenance,
current review permissions, current catalogue/destination collisions, amounts,
schedules, lock state and receipt policy. Source and target are read-only. These
independent checks are not a coherent future write lease: actual apply must
recheck authority/source/destination under its own bounded transaction and lock
strategy, including a dedicated write permission.

Success reports `financial_write_intent_validated_read_only`, run ID, aggregate
proposed/held counts and signature/prerequisite flags. `apply_enabled`,
`target_written` and `full_migration_complete` remain false. Holds may yield zero
proposed writes without becoming full readiness. Invalid artifacts exit 2 before
runtime reporting; runtime failures report blocked aggregates and exit 1. Private
student IDs, mappings, proposal digests, references and file paths are not emitted.
Keep signed artifacts in restricted audit storage, not Git. Types redact formatted
content and errors remain fixed/content-free.

Remaining: reviewed lifecycle/source transformation, separately authorized apply
permission, stable mappings, immutable journal/replay composition, student role
policy, pending application persistence and full financial reconciliation. No
existing persistence adapter is exposed as a standalone importer by this command.
