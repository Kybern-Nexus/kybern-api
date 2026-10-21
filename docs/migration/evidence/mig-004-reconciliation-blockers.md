# MIG-004 — Explicit reconciliation blocker reporting

## Scope

Add a deterministic fixed category/code list to the existing financial target
report. Keep scope limits distinct from held decisions, source coverage and
target discrepancies. Failed reports carry only an incomplete-assessment marker.
No command, permission, schema, HTTP, write path or completion flag is added.

## Verification requirements

- Unit-check every condition and category, deterministic order and uniqueness,
  original-form scope, resolved aliases, unrelated nonfinancial holds and invalid
  review/incomplete-report behavior.
- Use compiled CLI journeys after real isolated Identity/catalogue and paid
  Academy/Billing imports. Matching targets must retain scope/held blockers but
  no fabricated target discrepancy. Deliberate Academy drift must not invent
  Billing amount failure; deliberate Billing drift must surface graph and
  payment/fee/obligation coverage blockers.
- Failed extra-mapping provenance and mid-command approval expiry must retain
  only the incomplete marker, even when observed counts match.
- Preserve existing source/target fingerprints and private-output assertions.
  Run normal installment, full-payment, receipt-reissue and both expiry journeys
  against exact pinned V1 SQL; run `make check` and full race-enabled integration.

## Boundaries

Two scope limitations always remain: this command does not independently
authenticate external evidence or consume original artifact bytes. Another
command's successful proof is not automatically bound to this report. Original
application/waitlist target coverage also remains separate when those rows
exist. The list is not a completion certificate or a substitute for finance
review, full cross-run coverage or rehearsals. MIG-004 remains In Progress.

Tests use isolated databases at target schema 55 and V1 SQL copied read-only
from commit `8bcdc5248d998eeca681d3adf424e8693ebc5c7b`, tree
`7963bd08d15a4603fd9a97c52ca65ae7fdfd3f30`. Main local database, V1 code,
frontend and operational imports remain untouched.

## Local results

- `make check` passed: formatting, vet, OpenAPI validation, unit tests and all
  command builds.
- Blocker classification/incomplete-report unit cases passed ten race-enabled
  repetitions.
- All five normal/expiry compiled-CLI journeys passed against actual pinned V1
  SQL in 95.569 seconds, including matching/drift/provenance blocker assertions.
- Full race-enabled PostgreSQL/Redis integration passed (V1-import package
  212.831 seconds under concurrent local verification load).
- Main local remains clean schema 50; isolated current targets use schema 55.
