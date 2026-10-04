# MIG-003 historical enrollment persistence increment

Scope: internal full-payment Academy/Billing composition and tracked historical
provenance; not a signed operator apply workflow or full migration completion.
PR #188 merged as `f27c992b58eac4e5e0a4532368449b4acbc51a8d`, clearing migration 40
ordering. Migration 41 follows it without renumbering or editing applied SQL.

## Real verification coverage

- Real PostgreSQL native catalogue and imported Identity preparation, followed by
  full paid obligation/transaction/allocation/receipt and Academy graph persistence.
- Exact content/immutable proof inspection; replay insertion refuses adoption.
- Unimported learner, wrong destination, downstream profile collision, exhausted
  capacity, caller journal abort and late receipt failure leave no partial graphs.
- Wrong receipt learner is rejected by the deferred binding constraint at COMMIT.
- Confirmed applications without either live reservation causation or historical
  receipt still fail the original reservation invariant.
- Receipt UPDATE/DELETE, changed confirmation date and invented reservation fail.
- Four concurrent attempts produce exactly one winner; later live suspension is
  preserved, not reset by replay inspection/insertion.
- Zero fabricated reservations, roles or live outbox events.
- Populated migration down refuses destructive proof removal; empty full down/up
  succeeds. Strict rehearsal schema guard accepts clean 41 only.
- Unit tests cover invalid graph/link/lifecycle/precision inputs, absent form data,
  redaction and deterministic same-instant digest behavior without caller mutation.

## Local results

`make check` passes formatting, vet, OpenAPI validation, all tests and command builds.
The full race-enabled integration suite passes against PostgreSQL 17 on 5435 and
Redis on 6380 using `GOFLAGS=-p=1 make test-integration` (unchanged test coverage,
deadlines and four-writer race). Package parallelism is reduced only locally for
the shared Docker VM, not in CI. After final affected-row constraint/rollback-lock
hardening, provenance and full SQL migration lifecycle tests pass three repeated
race-detector runs; no assertions are skipped or weakened.

Existing Identity-role, Academy-approval, Workforce-import CLI and target-guard
tests also pass using archived V1 version-32 SQL source fixtures under the race
detector. This verifies those existing commands against the new target schema,
not source transformation or authentic-source approval for this new adapter.

Main local DB is unchanged at version 40, dirty=false. Zero temporary test
databases remain. V1 is untouched. No browser or new operator API exists for this
internal adapter; verification exercises actual durable SQL/constraints and
existing live HTTP/CLI journeys in the full suite. Exact publication commit and
final published-head CI results will be recorded in the PR discussion.
