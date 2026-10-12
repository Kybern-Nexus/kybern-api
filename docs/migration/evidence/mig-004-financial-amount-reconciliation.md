# MIG-004 increment evidence: payment-ledger amount coverage

Verification date: 2026-10-12

## Delivered increment

Extended the read-only Billing target reconciliation with exact integer-kobo
rollups for the student and waitlist payment ledgers. Amounts are partitioned
into same-payment aliases, duplicate-held rows, financial-plan holds,
student-write holds, and proposed imports. The economic source amount excludes
only explicitly reviewed same-payment aliases; the remaining source amount must
equal the sum of held and proposed buckets.

The report also sums the transaction amounts from each proposed graph that
matched its same-run V2 graph exactly. Target amount coverage is valid only when
all proposed graphs match and the exact target graph amounts equal proposed
source amounts. Totals are aggregate-only and use overflow-checked int64 kobo.

This proves payment-ledger amount coverage, not external provider/manual
evidence authenticity or reconciliation of every V1 financial entity.
`financially_reconciled`, `target_written`, and `full_migration_complete` remain
false. No database, API, or V1 changes are part of this increment.

## Verification

- `make check` passed: vet, OpenAPI validation, all unit tests, and command builds.
- Full race-enabled `make test-integration` passed against local PostgreSQL
  `localhost:5435` and Redis `localhost:6380`.
- Unit tests verify exact source/alias/held/proposed amount arithmetic and reject
  unaccounted source rows.
- The compiled CLI integration path verifies the amount partition, exact
  matching target amount, deliberate target drift rejection, privacy, and
  unchanged source/target fingerprints.
- `git diff --check` passed.

MIG-004 remains in progress pending a broader financial reconciliation covering
all relevant V1 entities and remaining source-evidence trust boundaries.
