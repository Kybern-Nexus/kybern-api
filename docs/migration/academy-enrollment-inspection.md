# Academy enrollment source inspection

`import-v1 inspect-academy-enrollments CUTOVER_RFC3339` inventories V1 student,
cohort, billing-record and payment-history relationships from one repeatable-read,
read-only source snapshot. It emits only aggregate counts, reason codes and a
checksum; it never emits names, emails, passwords, payment references, amounts
or source identifiers.

This is a readiness inspection, not an enrollment import. V1 has no canonical
application/reservation model, and its billing rows cannot establish a V2
obligation, payment, installment plan or enrollment without the separate MIG-004
financial reconciliation evidence. The report always leaves
`enrollment_import_ready`, `billing_reconciled`, `student_roles_assigned`,
`target_written`, and `full_migration_complete` false.

The snapshot binds cohort membership, student lifecycle/lock signals and the
existence of billing/payment relationships. Missing cohorts, orphan billing or
payment rows, missing billing records, unknown lifecycle/billing status and
invalid timestamps are surfaced as review blockers. It does not infer an
application, active enrollment, payment amount, disciplinary outcome, or role.

## Source pin and operator workflow

The command accepts only the reviewed V1 schema manifest (currently materialized
version 32, clean). A V1 database at a later schema version is deliberately
rejected: it must first be mapped and explicitly reviewed rather than silently
being treated as the same cutover source.

1. Use a least-privilege, read-only connection to a clean V1 version-32
   snapshot.
2. Choose a past cutover timestamp and run:

   ```sh
   KYBERN_V1_DATABASE_URL='postgres://...' \
     import-v1 inspect-academy-enrollments 2026-10-03T00:00:00Z
   ```

3. Retain the JSON report/checksum with the migration review. Resolve every
   reason code before proposing any persistence stage.

The command opens a repeatable-read, read-only transaction, sets a ten-second
statement timeout, limits each source table to 10,000 rows, a row to 1 MiB, and
the complete snapshot to 64 MiB. Its hash binds only canonical JSON source rows;
the printed report contains no source identifiers or personal/financial content.

## Verification

The PostgreSQL CLI integration test materializes the reviewed V1 schema through
version 32 and verifies stable checksums, privacy-safe output, no source writes,
active/non-active/lock accounting, missing-billing detection, unknown lifecycle
state detection, and dirty-schema rejection. The generic constrained fixture
also verifies an intentionally malformed cohort relationship is reported rather
than imported.

MIG-003 remains In Progress. This inspection creates no V2 records and does not
replace financial reconciliation, application/enrollment migration design, or
student-role assignment.
