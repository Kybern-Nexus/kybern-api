# Local application / migration baseline reconciliation — 2026-10-09

## Canonical sequence

GitHub `main` at `40250d8` includes PR #207 and migrations 1–44. Preserve those
published files unchanged. The previously unpublished application migrations
have been relocated without changing their SQL:

| Old local version | Canonical version | Change |
|---|---|---|
| 41 | 45 | Profile-independent Academy reporting |
| 42 | 46 | Platform-admin operational permissions |
| 43 | 47 | Instructor administration permission |

The integration branch combines the application work and `40250d8`. Fresh
installations use normal `migrate up` to 47. Canonical databases at 44 apply
45–47 normally. The migration driver rejects a clean version >=41 missing the
canonical legacy-enrollment provenance table, preventing silent skipped DDL.
Never use `force`, run historical down migrations, or erase the local data to
resolve this collision.

## Recognized local old-43 database only

Stop application/worker writers and any other migration process first. Use the
existing development `kybern_v2` database on loopback. Other databases and partial
histories require separate investigation; this procedure rejects them.

```sh
set -a
. ./.env
set +a
APP_ENV=development python3 scripts/reconcile-local-schema.py \
  --apply --backup-dir /private/tmp/kybern-schema-repair-UNIQUE
```

The script requires PostgreSQL client tools and a private directory outside the
repository. It checks version 43, makes a custom-format backup and checks its
archive listing, then acquires the same advisory lock as golang-migrate. It locks
the history row and existing domain tables, verifies the old reporting-view
signature, absence of canonical provenance, and the existing instructor grant.
It applies canonical 41–47 in one transaction and updates the history to 47 only
after comparing existing domain-row fingerprints. Existing permissions are
preserved; the new legacy-apply permission remains unassigned. No imports, role
assignments, sessions, enrollment or finance data are created by the repair.
Any SQL failure rolls the entire transaction back. The backup is never replaced.
An error requires inspecting the private log and a fresh directory for retry if
a dump has already been created. A successful repair cannot be replayed against
47; use the normal migration command afterward.

The dump contains private data. Keep it outside Git with restrictive permissions.
Do not restore over the working database automatically. If post-repair recovery
is needed, stop writers and restore the dump into a separate recovery database
first, then review and explicitly choose a restoration plan. Archive listing is
not a restore rehearsal.

## Migration tooling compatibility

Signed migration review/apply approval is now pinned to **47 exactly**. Older
44-bound apply approvals must be reviewed and signed again for the integrated
baseline; they are not silently upgraded. This does not enable an operator
import writer, grant migration permission, or complete MIG-003/MIG-004.
Older worktrees still use their own schema pins; do not point them at the repaired
application database or reuse their migration numbering for new changes.

## Local execution

On 2026-10-09 the recognized local database was reconciled from old 43 to canonical
47, clean. The transaction's existing-domain-row comparisons passed. The only
intended Identity catalogue addition was the unassigned legacy-apply permission.
Backup and execution receipt: `/private/tmp/kybern-db-reconciliation-20261009/`.
No V1 source or migration rehearsal database was touched. No automated tests were
run as part of this increment; compilation and contract generation are separate
checks, not regression or migration-rehearsal proof.

## Integration checks

- `go build ./cmd/...` passed for the combined backend.
- OpenAPI validation passed with external references disabled.
- Both frontends regenerated their clients from this checkout's OpenAPI.
- Both `pnpm typecheck` checks and `pnpm exec next build --webpack` builds passed.
- Canonical migration files 41–44 have no changes against `40250d8`.
- Automated regression suites and a fresh-database/reversal rehearsal were not
  run in this increment. Existing migration assertions were updated for version
  47; their execution remains outstanding before release.

## Pre-publication checks — 2026-10-10

The isolated PostgreSQL migration apply/rollback/reapply suite passed after
updating historical permission assertions to account for operational grants at
47. These tests create and remove their own temporary databases.
The OpenAPI compatibility exception is limited to documenting the already
enforced CSRF header on curriculum creation: the pre-existing gateway registers
that POST with browser-mutation checks. No middleware protection is relaxed.
All other breaking-change findings continue to fail the compatibility gate.

The final `TEST_DATABASE_URL=... go test -race -count=1 ./...` run passed,
including the PostgreSQL integration and migration lifecycle checks. `go vet`,
command builds, OpenAPI validation, and the compatibility gate also passed.
Redis integration was not enabled in that local run; GitHub CI covers Redis.
The earlier verification limitations above describe the October 9 increment,
not these October 10 pre-publication checks. No V1 import was executed.


## PR 226 compatibility review — 2026-10-15

The curriculum review POST already uses the gateway's browser-mutation guard.
Its required CSRF header is now documented with the same narrowly scoped
compatibility exception as curriculum creation; runtime protection is unchanged.
Application draft input permits omitted learning goals, while the stored profile
response retains its required string field (empty when omitted). Request and
response schemas are separate to preserve that existing response guarantee.
Migration lifecycle checks now include version 55 and its reversible admissions
column. Enrollment fixtures explicitly price courses and open course admissions;
historical import fixtures reconstruct admission-time state without opening the
imported catalogue to new applicants.
