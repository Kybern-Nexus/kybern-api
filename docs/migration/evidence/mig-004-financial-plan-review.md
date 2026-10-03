# MIG-004 obligation/allocation preflight — local evidence

This increment combines the exact signed payment and historical tuition reviews
with an explicit whole-transaction obligation/allocation plan. It does not
complete MIG-003 or MIG-004.

## Implemented

- Added `validate-financial-plan` operator CLI with bounded plan, prerequisite
  reviews/signatures and normalized payment evidence.
- Bound exact prerequisite review digests, common source/target/actor/cutover
  metadata, current expiry and the same trusted Ed25519 key across all approvals.
- Repeated current payment/tuition/source/destination/authority validation.
- Required one obligation per tuition candidate and one allocation/hold decision
  per source ledger transaction, with exact tuition and reviewed creation time.
- Rejected wrong-payer/student allocations, duplicate/missing coverage,
  candidate-payment omission, post-obligation chronology errors and overpayment.
- Supported only explicitly reviewed whole waitlist-deposit allocations or holds;
  never automatically linked by email or manufactured an application/enrollment.
- Reported proposed financial-state counts and preserved held student/payment
  and concrete installment-lock evidence requirements.

## Verification

- `make check`: format, vet, OpenAPI, all tests and builds.
- Full race-enabled `make test-integration` with PostgreSQL 5435/Redis 6380.
- Actual compiled CLI after real Identity import and catalogue approval/import,
  with database-enforced read-only source/target URLs and per-invocation
  source/relevant-target fingerprints and stdout/stderr privacy checks.
- Same compiled CLI workflow against real V1 SQL from pinned commit
  `8bcdc5248d998eeca681d3adf424e8693ebc5c7b`, clean migration version 32.
- CLI cases: replay, wrong obligation amount/creation time, wrong destination,
  mismatched prerequisite cutoff, altered prerequisite bytes, revoked permission,
  explicit deposit hold/allocation and signed-but-overpaying proposed allocation.
- Domain/contract cases: complete coverage, missing obligations/allocations,
  duplicate allocations, wrong payer, omitted candidate funds, prior approval hash/metadata,
  mixed trust, expiry, unverified review and unsupported signed fields.

## Boundaries

No V1 repository edits, schema/HTTP changes, live payment-provider calls,
financial/enrollment/receipt/role/notification writes, or production cutover.
External authenticity stays a human-review prerequisite. Installments, receipts,
operational target comparisons and full migration flags remain false. Pending,
partial and paid counts describe proposals only, not imported records.

Historical installment/lock/receipt evidence, unresolved waitlist/deduplication,
atomic application/enrollment/Billing persistence and per-entity reconciliation
remain outstanding. See [operator contract](../financial-plan-review.md).
