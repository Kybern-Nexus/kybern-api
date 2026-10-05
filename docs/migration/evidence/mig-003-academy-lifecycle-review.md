# MIG-003 increment: signed Academy lifecycle/profile review

## Implemented

- Added version-2 signed enrollment review with explicit mapped cohort,
  historical profile and lifecycle dates, checked using native Academy graph
  validation. No lifecycle dates or unknown form fields are fabricated.
- Added exact historical suspension/disqualification reason codes and explicit
  restriction chronology. Source unresolved states still require holds.
- Kept version 1 destination-only, rejecting even null new fields. Kept every
  readiness/write/role flag false and added only an aggregate lifecycle count.
- Redacted diagnostic formatting of signed review/profile structures.
- Required renewed independently signed financial intent after review changes.
- Changed no schema, HTTP/OpenAPI surface, live application flow or V1 files.

## Verified locally

- `make check`: formatting, vet, OpenAPI validation, all tests and command builds.
- `make test-integration`: real PostgreSQL/Redis race integration suite.
- Three race-detector runs of lifecycle contract tests, compiled enrollment CLI
  and financial plan/intent/native Billing preview journeys on PostgreSQL 17,
  localhost:5435. Real Identity/catalogue imports establish destination mappings.
- Actual CLI checks reject wrong cohort, missing lifecycle, changed source,
  revoked authority and stale signed intent. Repeated successful reviews remain
  read-only; source/target fingerprints and privacy assertions are preserved.
- Financial preview and deliberately rolled-back native Billing persistence
  remain compatible with a renewed version-2 lifecycle review.
- Archived V1 SQL migration compatibility passed the compiled enrollment and
  financial CLI race tests using isolated databases; no V1 files were edited.
- Final read-only check: main local database remains version 41, dirty=false;
  zero `kybern_test_%` databases remain. This increment ran no main migration.
- First CI attempt passed the migration importer journeys but exposed a timing
  assumption in the existing advisory-lock cleanup test. It now checks eventual
  release within five seconds after backend termination/panic, retaining the
  dead-session write rejection and competing-lock checks. Production lock code
  is unchanged; 30 real PostgreSQL race-detector repetitions passed.

## Remaining boundary

Reviewed payment confirmation is a claim, not independent financial proof.
Native Academy projection must bind it to Billing's exact threshold instant.
This increment performs no Academy persistence, role grants or cutover.
Authorized apply, provenance mappings/journal/replay and MIG-004 reconciliation
remain pending. Parent tasks remain In Progress; publication/CI evidence is
recorded on the PR and issue after the verified commit is pushed.
