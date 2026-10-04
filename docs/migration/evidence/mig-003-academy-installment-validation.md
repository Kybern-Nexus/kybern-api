# MIG-003 Academy installment relationship validation evidence

Scope: structural validation of materialized Academy/Billing installment
candidates. This is not an Academy import, source transformation, signed operator
apply, replay approval, student-role grant or overall migration completion.
MIG-003/MIG-004 remain In Progress. No schema/OpenAPI changes; target pin stays 42.

Implemented Academy-owned installment enrollment/current-lock types, preserving
manual suspension independently. Full-payment entry points remain full-only.
Orchestration binds payer/application, initial threshold seat confirmation,
submission chronology, snapshot cutoff and unpaid overdue/current-lock evidence.
Candidate formatting is redacted and validation returns content-free errors.

Local verification:

- `make check`: formatting, vet, OpenAPI, all unit tests and command builds pass.
- Three repeated race-enabled Academy and relationship unit suites pass.
- Full race-enabled PostgreSQL/Redis integration passes on 5435/6380 with local
  `GOFLAGS=-p=1`; assertions, deadlines, coverage and CI concurrency are unchanged.
- Real PostgreSQL relationship and unchanged full-payment persistence tests pass
  three repeated race runs on port 5435.
- New PostgreSQL test persists active/paid/overdue native Billing candidates and
  inspects exact stored graphs. Missing Academy lock evidence aborts a caller
  transaction after Billing inserts. Counts confirm rollback and zero Academy
  applications/enrollments/payment locks/outbox events in this isolated fixture.
- This verification is native storage compatibility, not a completed two-domain
  importer. No new browser/HTTP/operator surface exists to test.
- Main local database remains migration version 40 with `dirty=false`; zero
  temporary test databases remain. V1 and the user's main checkout edits were
  not modified; all work is isolated in the migration worktree.

Fixture corrections retained production invariants: receipt numbers use native
uppercase format; split collections get distinct provider transaction IDs and
the native allocator recomputes the first partial-payment status timestamp.
The pre-submission test separately validates both graphs before proving their
relationship is incompatible; no weakened model checks or assertions.

See [relationship contract](../academy-installment-relationship.md). Next scope
is migration-tracked Academy installment/lock provenance and insert-only atomic
persistence, including actual later live lock release and safe downgrade refusal.
