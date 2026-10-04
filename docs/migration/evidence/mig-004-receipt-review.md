# MIG-004 receipt/reissue verification

Scope: version-3 signed financial-plan read-only receipt proposals. No operational
receipt issuance, delivery, financial import or full reconciliation is claimed.

## Operator journey

Actual compiled `cmd/import-v1` verification follows real Identity and approved
Academy catalogue imports into disposable migrated PostgreSQL databases, with
authentic adapter-created destination mappings/provenance. Preflight source and
target connections enforce read-only mode. Each invocation compares selected
source and relevant target fingerprints, including payments, transactions,
receipts, installments, locks and outbox events, and checks output privacy.

Focused race-enabled verification passed with both the generic CI fixture and
actual V1 SQL archived from pinned commit
`8bcdc5248d998eeca681d3adf424e8693ebc5c7b`, clean migration version 32:

```sh
TEST_DATABASE_URL='postgres://kybern:kybern_local@localhost:5435/kybern_v2?sslmode=disable' \
KYBERN_V1_TEST_MIGRATIONS_DIR='<pinned archive>/apps/api/internal/database/migrations' \
go test -race -count=1 -run '^TestFinancialPlanReviewCommandAgainstPostgreSQL$' \
  -v ./internal/orchestration/v1import
```

CLI cases cover original historical receipt/replay, wrong amount, post-cutover
historical date, explicit stable-number reissue, rejected backdated reissue,
retained receipt holds, actual immutable target number collision, mixed student
reissue/held waitlist receipt coverage, and rejected reissue for a held allocation.
Existing signed payment/tuition/allocation/installment cases continue to run.

Domain tests cover exact coverage, missing/duplicate rows, duplicate numbers,
amount/currency/date errors, invalid number, arbitrary/backdated reissue, retained
holds and held-payment receipt rejection. Contract tests verify explicit signed
version 3 and prevent v1/v2 upgrades or incomplete receipt coverage. Existing
signature/digest/trust/authority/expiry controls continue to apply.

`make check` passes formatting, vet, OpenAPI validation, all tests and command
builds. Complete race-enabled PostgreSQL/Redis `make test-integration` passed
locally on ports 5435/6380. Temporary databases are test-harness owned and cleaned.
No schema/HTTP/frontend changes, V1 edits, operational financial imports or emails.
Target collision fixture rows are explicit test setup only, not preflight writes.

## Limits

Original receipt/contract/provider authenticity remains a human-review duty.
Reissues must omit issuance date: actual time belongs to the later persistence
adapter. Stable number is a new Kybern identifier, not a recovered provider/V1
receipt. Held students/payments/schedules/receipts prevent complete verification.
Existing target numbers require later durable proof/replay reconciliation.
Operational persistence, event linkage, receipt delivery and full source-to-target
financial reconciliation remain pending. MIG-003 and MIG-004 remain In Progress.
GitHub publication and exact-head CI evidence is recorded in issue #72 and the PR
after successful verification; no parent completion claim is implied.
