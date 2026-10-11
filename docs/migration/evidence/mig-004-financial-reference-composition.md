# MIG-004 increment evidence: composing financial reference decisions

Verification date: 2026-10-11

## Delivered increment

Composed the signed duplicate-reference review into normalized payment evidence
version 3 and financial plan version 4. V3 embeds the exact signed reference
review and binds its exact bytes in the evidence-review signature. Both reviews
must use the same trusted key and pinned source snapshot, and the evidence
review must be later than the duplicate decision.

Same-payment groups retain only their explicitly signed canonical payment in
normalized evidence. Alias rows stay in immutable source/group evidence but are
excluded from financial allocations, receipt decisions, installment paid
amounts and Billing materialization. Distinct-payment groups retain every
member, requiring independent evidence; omitted groups are held by default.
All evidence, plan, write-intent, projection, reconciliation and apply paths
revalidate the signed chain against source state. Unrelated financial
discrepancies, ambiguous paid-application ownership and provider-evidence
requirements remain blocking. No database migration or HTTP/OpenAPI change was
needed.

## Verification

- `go test ./internal/billing ./internal/orchestration/v1import` passed.
- Race-enabled PostgreSQL CLI integration tests passed against local PostgreSQL
  `localhost:5435`:
  `TestFinancialEvidenceReviewCommandAgainstPostgreSQL` and
  `TestFinancialPlanReviewCommandAgainstPostgreSQL`. The latter exercises the
  signed same-payment alias through financial plan, write intent and apply
  checks and confirms the alias does not create an extra Billing transaction.
- `make check` passed: vet, OpenAPI validation, `go test ./...`, and command
  builds.
- Race-enabled `make test-integration` passed against local PostgreSQL
  `localhost:5435` and Redis `localhost:6380`.
- `git diff --check` passed.

These checks establish local verification only; publication/CI and merge remain
required before the increment is recorded as complete in GitHub.
