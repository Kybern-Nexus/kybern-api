# MIG-004 increment evidence: payment artifact binding

Verification date: 2026-10-12

## Intended contract

Payment evidence document version 4 preserves signed duplicate-reference
selection and requires every selected payment row to carry the lowercase
SHA-256 and restricted record locator for both its original payment evidence
artifact and its fee evidence artifact. The outer review signature binds these
values and the evidence bytes to the pinned V1 financial snapshot. Plan version
5 is required to consume version-4 evidence; versions 1–4 cannot silently
consume it.

The hash and locator establish which restricted artifact bytes and record the
trusted reviewer approved for the selected source row. The CLI does not retrieve
or parse those artifacts, call Paystack, validate provider authenticity, or
independently establish manual approver authority. Therefore
`external_authenticity_verified` remains false.

## Verification

- Focused `go test ./internal/billing ./internal/orchestration/v1import` passed.
- `make check` passed: formatting, vet, OpenAPI validation, all unit tests, and
  command builds.
- Race-enabled `TestFinancialPlanReviewCommandAgainstPostgreSQL` passed against
  local PostgreSQL `localhost:5435`. The compiled CLI validated evidence v4 and
  plan v5 through plan, write-intent and projection preflights with a same-
  payment alias. It asserted the selected payment/fee artifact-binding counts,
  no external-authenticity claim, read-only source/target fingerprints, and no
  disclosure of artifact hashes or locators.
- Full race-enabled `make test-integration` passed against PostgreSQL
  `localhost:5435` and Redis `localhost:6380`.
- Read-only PostgreSQL checks confirmed zero temporary test/rehearsal databases
  remained and main `kybern_v2` remained at schema version 50, `dirty=false`.
- `git diff --check` passed. No database migration, API/OpenAPI surface, or V1
  source change was made.

Publication and GitHub CI/merge remain outstanding before this increment is
checked complete on MIG-004.
