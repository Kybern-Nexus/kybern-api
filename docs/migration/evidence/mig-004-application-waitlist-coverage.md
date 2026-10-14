# MIG-004 increment evidence: application and waitlist source financial checks

## Delivered increment

The read-only Billing target reconciliation now reports aggregate counts for
V1 cohort applications (paid and pending), waitlist rows, and waitlist payment
rows. Its source-valid flags are backed by the existing exact consistency
checks: a paid application must resolve unambiguously to a source payment with
the same normalized payer email; a pending application must not have a matching
payment; and waitlist stored totals/deposit flags must agree with its payment
ledger.

These are source-side financial checks, not target application/profile
reconciliation. Those target records are created under a separate signed
pending-application import run; the command does not yet verify that run's
journal or its source-to-target mappings. External provider/manual evidence
authenticity and full financial reconciliation remain unverified. All
completion/write flags remain false.

## Verification

- Unit tests cover paid/pending application classification, payer mismatch,
  waitlist amount mismatch, and pending application status counts.
- Compiled CLI PostgreSQL integration checks the report fields and validity
  flags against the empty application/waitlist fixture, while preserving
  read-only source/target behavior and false completion flags. Non-empty paid,
  pending, and waitlist cases are covered by the focused unit test.
- `make check` passed: vet, OpenAPI validation, all unit tests, and command
  builds.
- Full race-enabled `make test-integration` passed against local PostgreSQL on
  port 5435 and Redis on port 6380.
- The focused compiled CLI test `TestAcademyApplyCommandAgainstPostgreSQL`
  passed against the local PostgreSQL integration service, including source and
  target fingerprint checks.
- `git diff --check` passed.
