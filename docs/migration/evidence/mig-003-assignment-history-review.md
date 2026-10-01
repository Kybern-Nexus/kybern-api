# MIG-003 signed assignment-history review evidence

## Increment

Completed V1 Academy assignments and their recorded results are validated as
read-only legacy history. The increment does not import assignments, grades,
files, enrollments, notifications, mappings, or migration receipts.

## Verified behavior

- `import-v1 validate-academy-assignment-history` accepts only exact,
  Ed25519-signed, bounded reviews that preserve every inspected definition and
  submission as recorded.
- Validation binds the review to the pinned source database, submission count,
  complete source checksum, cutover, expiry, and current reviewer authority.
- The source and isolated V2 target transactions are both read-only.
- Incomplete history, score/timestamp gaps, source drift, suspended reviewers,
  and removed required permissions fail without writing either database.
- Successful and repeated validation leave source and target fingerprints
  unchanged. Reports contain only aggregates and retain all import/provenance
  flags as false.

## Local verification

Executed on 2026-10-01 against PostgreSQL 17 through localhost port 5435:

```text
make test-import-v1
go test -count=1 ./internal/orchestration/v1import
go vet ./internal/orchestration/v1import ./cmd/import-v1
go build -o /tmp/kybern-import-v1 ./cmd/import-v1
```

The race-enabled import suite passed, including
`TestAssignmentHistoryReviewCommandAgainstPostgreSQL`. It created and removed
only isolated `kybern_test_*` databases. No production, V1 portfolio, or
ordinary local development database was modified.

## Remaining boundary

MIG-003 remains In Progress. Durable immutable history storage, source-file
manifest validation, enrollment reconciliation, and a separately reviewed
ongoing-work migration remain future work.
