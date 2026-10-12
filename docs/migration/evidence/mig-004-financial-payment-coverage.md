# MIG-004 increment evidence: payment-ledger coverage in target reconciliation

Verification date: 2026-10-12

## Delivered increment

Extended the existing read-only `reconcile-financial-target` report to account
for every V1 payment-ledger row using aggregate-only dispositions: reviewed
same-payment aliases, duplicate rows held, financial-plan-held allocations,
student-write-held rows, and rows proposed for import. The report separately
counts proposed rows compared to V2 and source rows not compared.

The reconciliation now fails closed if the signed dispositions do not partition
the exact source payment rows or the evidence/allocation coverage is inconsistent.
It does not expose source row IDs or payment references. It continues to compare
the proposed graphs against the same-run imported Billing graph and does not
repair either database. Other V1 financial entities and external payment-evidence
authenticity remain outside this increment; `financially_reconciled`,
`target_written`, and `full_migration_complete` remain false.

## Verification

- `make check` passed, including vet, OpenAPI validation, all unit tests, and all
  command builds.
- `make test-integration` passed with race detection against local PostgreSQL
  `localhost:5435` and Redis `localhost:6380`.
- Added coverage tests for every source-row disposition and rejection of an
  unaccounted source payment row.
- The compiled CLI PostgreSQL lifecycle now asserts aggregate coverage totals,
  source-to-target compared-row scope, privacy, and unchanged source/target
  fingerprints while retaining the intentional false reconciliation flags.
- `git diff --check` passed.

No database migration, API/OpenAPI, frontend, or V1 repository changes are part
of this increment. MIG-004 remains in progress.
