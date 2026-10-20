# MIG-004 — Pending-application reconciliation expiry

## Reproduced bug

The pending-application report checked its signed migration review before work
started and during initial authorization, but did not check it again after
target inspection. An eight-second review, genuinely signed before the first
committed pending import, demonstrates that a lock wait can carry inspection
beyond expiry. Old code exited zero with `status: reconciled` and
`target_compared: true`; both application/profile graphs and four mappings
matched, but the signed review was no longer current.

## Fix and regression

The command revalidates the review and context after target inspection, before
final target comparison/status. Source-population partition validation also
precedes the final comparison flag. Expiry gives a redacted nonzero failure and
blocked report; observed matching counts remain diagnostic only. It does not
modify an application, extend a payment window, or repair/replay an import.

The compiled CLI regression imports an unpaid submitted application and draft,
keeps a paid source row held, then locks the target mapping table after journal
and authority checks until 100ms after expiry. It asserts two matched graphs,
four matching mappings and a completed journal, but no target success/write or
full-migration flag. Source, target and silent Identity/Billing/enrollment/
outbox fingerprints remain unchanged, and output is checked for private values.
It uses the same bounded lock coordinator as the financial expiry regression,
with separate report-specific assertions. No clock injection, modified journal
or disabled domain guard is used for either regression.

## Verification requirements

- Reproduce success-after-expiry on the old pending reporter.
- Repeat the fixed pending expiry journey under the race detector.
- Verify normal installment/full-payment/receipt-reissue reports and both
  financial/pending expiry regressions against exact pinned V1 SQL.
- Pass `make check` and full race-enabled PostgreSQL/Redis integration.

## Boundaries

This is migration review freshness, not student admission approval or learner
application retention. No schema, HTTP/OpenAPI, frontend, V1 or operational
import change. Main local database is not migrated or imported; isolated targets
use schema 55. V1 SQL is copied read-only from pinned commit
`8bcdc5248d998eeca681d3adf424e8693ebc5c7b`, tree
`7963bd08d15a4603fd9a97c52ca65ae7fdfd3f30`. Full financial reconciliation and
external evidence authenticity remain pending; MIG-004 stays In Progress.

## Local results

- The new CLI regression reproduced success after expiry on the old reporter
  (20.350 seconds).
- The fixed pending expiry regression passed twice under race (82.490 seconds
  combined while the broader suites ran concurrently).
- `make check` passed: formatting, vet, OpenAPI validation, unit tests and all
  command builds.
- All five normal/expiry compiled-CLI journeys passed against actual pinned V1
  SQL in 104.563 seconds combined, including the shared lock coordinator.
- Full race-enabled PostgreSQL/Redis integration passed (V1-import package
  227.966 seconds under the concurrent local verification load).
- Main local remains schema 50 with `dirty=false`; isolated targets use 55.
