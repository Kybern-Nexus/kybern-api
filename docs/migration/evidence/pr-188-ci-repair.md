# PR #188 integration CI repair

The original failed run was `37119613225` on `fb53319a6bd428517651591d3e1c89afaaa6691a`.
Backend and migrations passed; infrastructure integration failed.

## Causes and repairs

- Migration 40 seeds `platform.admin`, `academy.instructor` and their permission
  links. The HTTP legacy-role fixture attempted an already granted permission;
  the CLI fixture tried to recreate seeded role keys and assumed empty roles.
  Both now reuse the actual catalogue and pin its complete sorted permission
  snapshot in the explicit test approval. Production exact-set verification is
  unchanged. A new negative case rejects an empty approval of seeded privileges;
  existing catalogue-drift, revocation/replay and unrelated-grant cases remain.
- The shared migration target guard still required clean version 39. It now
  explicitly requires clean version 40; it does NOT accept arbitrary versions.
  Real PostgreSQL regressions reject versions 39/41 and dirty version 40.
- Populated metadata rollback tests now include migration 40 in their down-step
  counts and expect 40 after re-up, retaining the original metadata rollback,
  live-record preservation and missing-provenance replay rejection assertions.
- Operator prerequisites now match clean target version 40. Existing historical
  evidence recording what earlier runs observed at version 39 is unchanged.
- Current merged main is integrated with an ordinary merge, without rewriting
  the branch's existing commits. No migration SQL or existing Resend implementation
  was modified by this repair. V1 and unrelated untracked files remain untouched.

## Local verification

- `make check`: formatting, vet, OpenAPI validation, all tests and command builds.
- Focused race-enabled real PostgreSQL tests for HTTP legacy-role authorization,
  compiled Identity role-import CLI, Academy approval recording/rollback and
  Workforce import/resume/replay/rollback.
- Full race-enabled PostgreSQL/Redis integration suite:

```sh
GOFLAGS='-p=1' \
TEST_DATABASE_URL='postgres://kybern:kybern_local@localhost:5435/kybern_v2?sslmode=disable' \
TEST_REDIS_URL='redis://localhost:6380/0' make test-integration
```

All packages pass. Package-level parallelism is reduced locally for the shared
Docker database; no test deadlines, assertions, tests or CI concurrency settings
were weakened. This includes real CLI subprocesses and network HTTP journeys,
not only unit tests. There is no changed frontend/API contract to exercise in a
browser for this repair.

The repaired Identity roles, Academy approvals, Workforce import and target-guard
journeys also pass under the race detector with source databases built from the
archived 32 V1 SQL migrations, using `KYBERN_V1_TEST_MIGRATIONS_DIR`. Source checks
remain pinned to clean V1 version 32 and the reviewed schema inventory. This does
not independently authenticate a production source's custody or grant write
authority. Final published-head CI results are recorded in the PR discussion
after completion. The main local database is
not an import target and no schema up/down is run against it. Broader MIG-003 and
MIG-004 completion is not claimed by this CI repair.
