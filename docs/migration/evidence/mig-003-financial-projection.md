# MIG-003 native Billing projection evidence

Read-only operational CLI and pure source-to-native materialization after merged
PR #203. No schema/HTTP changes, operator apply, roles or journal writes. Target
pin remains 43; main/V1/unrelated work must remain untouched.

Unit verification covers partial/full payment, manual local identity, overdue
schedule, historical/reissued receipts, explicit fees separate from gross, uneven
schedules, native graph validation, repeatability/stable typed IDs independent
of run, namespace separation, future/lossy time and source-drift rejection,
unknown-fee/unsigned refusal and formatting redaction.

Real compiled CLI verification follows genuine Identity/catalogue imports,
checks read-only source/target fingerprints and rejects altered proposal/artifact
bytes, current authority revocation, source drift and old unknown-fee evidence.
Held students remain explicit. The projected installment graph is inserted and
exactly inspected through the existing native Billing adapter inside an isolated
transaction that is deliberately rolled back. No operational CLI writer is
enabled and no Academy application or migration provenance is invented.

Final local checks passed:

- `make check`: formatting, vet, OpenAPI, units and all command builds.
- Three final repeated PostgreSQL race/compiled CLI journeys, including native
  adapter exact-content inspection followed by deliberate rollback.
- Three additional race runs of the pure projection matrix, including equal-time
  ordering/artifact-order independence, all-held coverage and receipt reissues.
- Full real PostgreSQL 17 (5435) / Redis (6380) race integration suite.
- Compiled CLI/native-adapter journey using the archived actual pinned V1 SQL.
- `git diff --check`; final main DB observation is clean version 41, and zero
  isolated test databases remain. This increment never migrated the main DB;
  all test writes were isolated and deliberately rolled back or cleaned up.

The initial full-paid unit fixture incorrectly retained `good_standing` and was
rejected by source reconciliation. It now explicitly uses V1's `paid_in_full`.
Fixture cutoffs are created at microsecond precision before signing, rather than
weakening the native timestamp guard. V1 and concurrent unrelated changes remain
untouched. No HTTP/browser surface changed; the compiled CLI is the live surface.
Exact published-head CI is recorded in the pull request and parent issue.
MIG-003/MIG-004 remain In Progress.

See [projection contract](../financial-projection.md).
