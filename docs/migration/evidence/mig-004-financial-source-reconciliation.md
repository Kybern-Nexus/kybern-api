# MIG-004 financial source reconciliation evidence

## Increment

Adds `import-v1 reconcile-financial-source CUTOVER_RFC3339`. Billing owns the
integer financial checks; orchestration reads the pinned V1 source, normalizes
address keys through Identity and emits an aggregate snapshot/report.

## Verification — 2026-10-03

- `make check` passes formatting, vetting, OpenAPI validation, all current tests
  and command builds.
- The full CI-equivalent `make test-integration` PostgreSQL/Redis race suite
  passes against local ports 5435/6380.
- The actual compiled CLI passes against generic CI fixtures and real V1 SQL
  materialized from commit `8bcdc5248d998eeca681d3adf424e8693ebc5c7b`, migration
  tree `7963bd08d15a4603fd9a97c52ca65ae7fdfd3f30`.
- Source connections enforce `default_transaction_read_only=on`; source
  fingerprints remain unchanged on every successful and rejected invocation.
  An invalid target URL is configured deliberately to prove this report needs
  no V2 connection.
- Verified separate student/waitlist kobo totals, normalized paid-application
  ownership, stable/drift-sensitive snapshot hashes, mutable-total mismatch,
  overpayment, reference duplication across ledgers, missing/wrong application
  evidence, manual-payment obligations, future timestamps, dirty source and
  10,001-row rejection. Generic fixtures additionally cover malformed decimals
  and missing foreign-key targets prohibited by real V1 constraints.
- Domain tests cover unknown lifecycle/payment statuses, incomplete stored
  totals, installment-lock evidence, duplicate rows, zero/negative/ambiguous
  amounts, checked int64 overflow, zero UUIDs and invalid provider references.
- Public output excludes emails, source identifiers, references, credentials,
  names, phones and application goals. Source input formatting is redacted.

## Remaining work

This source report is not full financial reconciliation. Provider exports,
approved manual evidence, reviewed course tuition/currency, financial reference
deduplication, target allocation/receipt/obligation/installment plans and V2
per-entity comparisons remain required. All full financial/migration approval
flags remain false. MIG-003 and MIG-004 remain In Progress. No schema or HTTP
changes are introduced; V1 and operational financial records are unchanged.
