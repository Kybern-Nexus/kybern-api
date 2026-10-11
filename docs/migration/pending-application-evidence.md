# Unpaid application/profile writer — local verification

Verified on the publication branch `feat/mig-003-pending-applications`.
GitHub issue71 tracks the published commit, PR and exact-head CI separately.
This is increment evidence, not full migration/reconciliation/cutover approval.

## Checks passed

- `make check`: formatting, vet, OpenAPI validation, all tests and command builds.
- `make test-migrations`: real isolated PostgreSQL up/down/up lifecycle through
  version52, including removal of an explicit test grant and unassigned re-up.
- `make test-integration`: full PostgreSQL17/Redis race suite; the final V1-import
  package run passed in117.473s. The generic source fixture now uses actual
  timestamp types for application creation and waitlist joining.
- Actual pinned V1 SQL32 materialization, two repeated race runs of the compiled
  operator journey (16.62s and12.65s), using:

```sh
KYBERN_V1_TEST_MIGRATIONS_DIR=/private/tmp/apps/api/internal/database/migrations \
TEST_DATABASE_URL='postgres://kybern:kybern_local@localhost:5435/kybern_v2?sslmode=disable' \
go test -race -count=2 -run '^TestAcademyApplyCommandAgainstPostgreSQL$' -v ./internal/orchestration/v1import
```

The helper also executes in the full-payment and historical-receipt-reissue
compiled CLI journeys within the complete integration suite.

## Verified real-command behavior

The executable uses an enforced read-only source and writable isolated target.
It verifies separate signed files, inspection checksum/count, current permission
and mapped existing catalogue/Identity provenance. A draft and expired form
import together with an explicit paid-row hold. Source form/Identity references
are synthetic private fixtures, not real applicant data.

- Missing current permission blocks initial apply and completed replay.
- Read-only preflight returns counts without changing any target rows.
- A forced failure in the second profile insert rolls back the first graph,
  both graphs' identifier mappings and the complete journal transaction.
- Separately signing a paid row as unpaid still fails, without target mutation.
- A changed source learning goal invalidates the signed snapshot.
- Two competing real CLI processes yield exactly one initial two-graph import;
  the other safely replays or returns busy. A subsequent retry verifies replay.
- Completed replay creates no duplicate graphs and writes nothing.
- Original draft timestamps and pending/unverified Identity state are preserved.
- A later suspended account remains suspended on replay; no reactivation occurs.
- A later target form edit blocks replay without resetting that edit.
- Output is aggregate-only; private emails and account IDs do not appear.
- Fingerprints prove unchanged source, Identity users/credentials/roles, outbox,
  Academy enrollments/reservations and Billing payments/transactions/receipts/plans.

Pure model/trust tests cover signature tampering, invalid scopes/modes/targets,
duplicate decisions, future cutover, malformed money/booleans, payment references,
paid-email exclusions, explicit name splitting, original dates and redaction.

## Cleanup and boundaries

After all runs, read-only compose checks confirmed:

```text
main kybern_v2: version50, dirty=false
temporary kybern_test_* databases:0
new academy.legacy_application.apply permission in main:0
```

No migration/import ran against main, no real emails were sent, and V1/frontend/
HTTP API/CMP were not modified. Application-only Identity resolution, paid
deposits, duplicate aliases/archive, remaining adapters, full destination
reconciliation and cutover remain outstanding. MIG-003/MIG-004 stay In Progress.
