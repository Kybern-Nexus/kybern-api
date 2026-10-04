# MIG-003 Academy enrollment source-inspection evidence

## Increment

This increment adds `import-v1 inspect-academy-enrollments CUTOVER_RFC3339`.
It inspects a pinned, read-only V1 version-32 source and reports only aggregate
cohort/student/billing/payment relationship readiness plus a source checksum.

## Verification

- The actual CLI was compiled and run against an isolated PostgreSQL V1 schema
  materialized through the reviewed version 32.
- The test used `default_transaction_read_only=on` and compared a source
  fingerprint before and after every command invocation.
- It covered stable checksums; active/non-active/manual-lock counts; missing
  billing; unknown lifecycle state; privacy-safe output; and dirty-schema
  rejection. The generic fixture also covers an invalid student/cohort
  relationship that the real V1 foreign key correctly forbids creating.
- The local V1 repository currently includes migrations 33 and 34. The command
  correctly rejected that later schema instead of relaxing the version-32 source
  pin. The verification therefore materialized only migrations 1 through 32 in
  a temporary directory; the V1 repository and the ordinary development
  database were not modified.

## Boundary

No V2 application, reservation, enrollment, student-role, obligation, balance,
payment, credential, email, or grade/history record was created. MIG-004 must
reconcile financial data; a separately reviewed enrollment persistence stage
must define the target business state. MIG-003 remains In Progress.
