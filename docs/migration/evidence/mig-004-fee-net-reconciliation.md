# MIG-004 — Reviewed fee and net amount controls

## Scope

Extend `reconcile-financial-target` with aggregate selected-evidence fee/net
partitions and exact-matching target fee/net totals. There is no new command,
HTTP surface, migration, import write or provider call. MIG-004 remains In
Progress; this is not independent evidence authentication or bank settlement.

## Verification contract

- Unit tests cover explicit zero and gross-equal fees, unknown fees, plan-held,
  student-write-held and proposed rows, exact partitions, negative/over-gross
  fees, wrong currency, duplicate/missing/extra row coverage, unknown
  dispositions, missing/duplicate writers and integer overflow.
- Compiled CLI journeys cover full-payment, installments and receipt reissue
  after genuine isolated Identity/catalogue and Academy/Billing imports. A
  known 150-kobo fee and gross-minus-150 target net are independently asserted.
- The same journeys compare every reported disposition to signed evidence,
  expose any unresolved source fee scope, and confirm conflicting target
  graphs contribute zero verified gross, fee and net amounts. Source and
  target fingerprints are unchanged by reports; existing output privacy,
  authority, provenance and source-snapshot regressions remain enforced.
- Run `make check`, full race-enabled `make test-integration`, and the three
  focused command journeys against both generic CI and exact pinned V1 SQL.

## Safety boundaries

Private V1 SQL copies are read from pinned commit
`8bcdc5248d998eeca681d3adf424e8693ebc5c7b`, tree
`7963bd08d15a4603fd9a97c52ca65ae7fdfd3f30`, without modifying V1. Tests create
and clean their own isolated databases; the main local database is not migrated
or imported. Reports preserve held decisions, current target state and false
full-reconciliation/write/completion flags. Unknown selected fees and unresolved
duplicate holds cannot claim complete source fee coverage. Net totals are
arithmetic controls, not proof of provider or bank settlements.

## Local results

- `make check` passed: formatting, vet, OpenAPI validation, unit tests and all
  command builds.
- The full race-enabled `make test-integration` suite passed against PostgreSQL
  on 5435 and Redis on 6380; the V1-import package completed in 124.099 seconds.
- All three focused race-enabled compiled-CLI journeys passed against the
  generic fixture (33.805 seconds) and the exact pinned V1 SQL (35.675 seconds).
- Main local database remains schema 50 with `dirty=false`; isolated current
  targets use schema 55. V1 remains untouched.
