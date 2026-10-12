# MIG-004 increment evidence: source obligation coverage

## Delivered increment

Extended read-only Billing target reconciliation to account for every V1
`student_billing` row using the existing signed tuition and student-write
decisions. The report partitions source `total_due` amounts into tuition-held,
student-write-held, and proposed obligations using exact integer kobo and
overflow checks. Each source billing row must have exactly one signed tuition
decision, and the row counts and amounts must partition without gaps.

For proposed obligations, the report sums `amount_due` from the projected graph
only when its complete payment graph matches the same-run V2 Billing graph
exactly. Target obligation coverage is false for any missing or conflicting
graph. This is distinct from transaction/collection amount coverage.

The report remains aggregate-only. It does not claim application/waitlist row
reconciliation, provider/manual evidence authenticity, full financial
reconciliation, target writes, or cutover readiness. The
`financially_reconciled`, `target_written`, and `full_migration_complete` flags
remain false. No schema, HTTP, OpenAPI, or V1 changes are included.

## Verification

- Focused unit tests cover full source billing-row partitioning, each held and
  proposed amount bucket, and rejection of uncovered source billing rows.
- Compiled CLI PostgreSQL integration verifies source and target amount coverage
  and that a deliberately corrupted target graph causes both target amount
  checks to fail without modifying either database.
- `make check` passed: vet, OpenAPI validation, all unit tests, and command
  builds.
- Full race-enabled `make test-integration` passed against PostgreSQL on
  `localhost:5435` and Redis on `localhost:6380`, including the compiled
  read-only CLI journey.
- `git diff --check` passed.
