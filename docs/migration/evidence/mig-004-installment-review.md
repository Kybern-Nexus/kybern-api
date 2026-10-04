# MIG-004 historical installment/lock verification

Scope: version-2 signed financial-plan **read-only preflight**. No operational
import, receipt verification or full financial reconciliation is claimed.

## Verified operator journey

The real compiled `cmd/import-v1` journey performs actual Identity and approved
Academy catalogue imports into disposable migrated PostgreSQL databases before
running the composed financial preflight. It uses adapter-created provenance,
not hand-made person/course mapping substitutes. All preflight invocations use
database-enforced read-only source and target URLs.

Focused race-enabled CLI verification passed against both the generic CI fixture
and SQL archived from exact V1 commit
`8bcdc5248d998eeca681d3adf424e8693ebc5c7b`, clean migration version 32:

```sh
TEST_DATABASE_URL='postgres://kybern:kybern_local@localhost:5435/kybern_v2?sslmode=disable' \
KYBERN_V1_TEST_MIGRATIONS_DIR='<pinned archive>/apps/api/internal/database/migrations' \
go test -race -count=1 -run '^TestFinancialPlanReviewCommandAgainstPostgreSQL$' \
  -v ./internal/orchestration/v1import
```

Cases exercise explicit version-2 re-signing, active plan/replay, contributions
below the initial threshold remaining pending, altered due/activation dates,
retained holds, a real source `payment_locked` state with concrete reviewed
overdue installment/lock, wrong lock sequence and post-cutover lock rejection.
Existing version-1 payment/tuition/allocation rejection cases still run.
Fingerprint comparisons include source ledgers/students/bills and relevant target
Identity/course/enrollment/payment/plan/installment/payment-lock/outbox state.
Aggregate output privacy is checked on successful and rejected commands.

Domain tests cover pending/active/paid/full-payment and hold dispositions;
amount/sequence/coverage/terms errors; incorrect activation, completion, due and
paid timestamps; missing/spurious/wrong/premature/future lock evidence; strict
grace-boundary and source lock/status disagreement. Contract tests verify that
version 1 is not upgraded, version 2 requires complete decision count, opaque
audit references are enforced, and signed bytes cannot be altered. Existing
signature, prerequisite digest, trust, actor, source, cutoff and expiry checks
continue to apply.

`make check` passes formatting, vet, OpenAPI validation, all tests and command
builds. The complete race-enabled PostgreSQL/Redis `make test-integration` passed
on ports 5435/6380. Fixtures are disposable and cleaned by the test harness.
No schema/HTTP changes, V1 edits or production financial/enrollment writes.

## Limits

Historical agreements and original evidence authenticity are the authorized
reviewer's responsibility. Incompatible or missing schedules remain explicit
holds. `installments_verified` stays false when any student/payment/schedule is
held; a valid review is not a write lease or provider authentication. Receipts,
operational persistence, activation/release event linkage, source-to-target
financial comparison and full reconciliation remain pending. MIG-003 and
MIG-004 remain OPEN / In Progress. Publication and exact-head CI evidence belongs
in GitHub issue #72/PR after these checks pass, not a premature parent completion.
