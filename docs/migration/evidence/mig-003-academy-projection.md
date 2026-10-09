# MIG-003 increment: read-only native Academy projection

## Implementation

- Added linked application/profile/enrollment candidates using version-2 signed
  historical evidence and freshly materialized native Billing records.
- Bound full/initial payment confirmation to the exact Billing threshold instant;
  signed mismatched claims are rejected, not repaired.
- Preserved explicit manual status history independently of current installment
  payment locks. Stable typed IDs reuse the reserved Billing application identity.
- Kept unresolved holds, unknown profile fields and all apply/write/completion
  flags unchanged. Aggregate-only CLI output and redacted native diagnostics.
- Added a compiled `preview-academy-projection` operator command. No HTTP API,
  schema migration, main-database migration, roles, events or V1 edits.

## Verification scope

Pure signed-fixture tests cover full, partial, manual, overdue, reissue,
equal-time collections, holds, manual suspension/disqualification, threshold
mismatch and unknown historical profiles. Compiled CLI tests reuse actual
Identity/catalogue imports, preserve source/target fingerprints and reject
revoked authority, modified source, substituted bytes and re-signed threshold
disagreement. Native Billing/Academy insertion and exact inspection run only
inside an intentionally rolled-back isolated transaction.

Local verification passed: `make check`, the full real PostgreSQL/Redis race
integration suite, three repeated race runs of pure projection and compiled
financial/Academy CLI journeys (including expanded fingerprints), and compiled
CLI/native rollback against archived actual V1 SQL migrations. `git diff --check`
passes. Final read-only database check found version 41, dirty=false and zero
`kybern_test_%` databases; this increment ran no main-database migration.

Publication/final-head CI results are recorded on the PR and issue only after
verification completes. MIG-003/MIG-004 remain In Progress; authorized apply,
immutable provenance mappings/journal/replay, roles, pending applications and
reconciliation remain required.
