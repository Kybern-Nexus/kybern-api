# MIG-004 increment evidence: read-only Billing target reconciliation

Verification date: 2026-10-11

## Delivered increment

Added `import-v1 reconcile-financial-target`, a read-only comparison of the
signed proposed historical Academy payment graphs against the native Billing
graphs created by the same completed import run. It verifies the signed apply
approval and financial write intent, current authority and review validity,
source snapshots, completed immutable import journal, exact row/batch scope,
legacy-ID mappings, and Identity/catalogue destinations before comparison.

The report contains aggregate-only matching, missing, and conflicting counts
for payment graphs, payments, transactions, allocations, receipts, installment
plans, and installments. A conflicting graph is conservatively attributed to
each entity in that graph. The report omits private identifiers and payment
references. It uses the immutable import-run timestamp for reissued receipts
and never repairs or writes data. It explicitly does not certify external
provider authenticity, all V1 financial rows, overall financial reconciliation,
or migration/cutover completion.

Operator behavior and limitations are documented in
[`financial-target-reconciliation.md`](../financial-target-reconciliation.md).

## Verification

- `make check` passed: `go vet ./...`, OpenAPI validation, `go test ./...`, and
  `go build ./cmd/...`.
- `make test-integration` passed with race detection against the configured local
  PostgreSQL `localhost:5435` and Redis `localhost:6380` services.
- The PostgreSQL-backed V1 import integration package passed, including the
  compiled CLI comparison for full-payment and installment flows, matching and
  deliberate target-drift reports, privacy checks, and source/target
  fingerprint checks proving the reconciliation command made no changes.
- `git diff --check` passed.

No migration or HTTP/OpenAPI change is part of this increment. The parent
MIG-004 remains in progress pending the remaining source-evidence authenticity,
deduplication, broader validation, complete financial reconciliation, and
cutover criteria.
