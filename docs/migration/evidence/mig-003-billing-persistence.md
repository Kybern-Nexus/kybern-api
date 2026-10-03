# MIG-003 Billing persistence adapter verification

Scope: domain-owned insert-only payment graph persistence and exact target
inspection. This is not an operator apply command or full financial import.

## Real PostgreSQL journey

Race-enabled `TestLegacyPaymentPersistenceAgainstPostgreSQL` uses a disposable
database created from all tracked V2 migrations, actual native Billing models,
real transactions, constraints and immutable collection triggers:

```sh
TEST_DATABASE_URL='postgres://kybern:kybern_local@localhost:5435/kybern_v2?sslmode=disable' \
go test -race -count=1 -run '^TestLegacyPaymentPersistenceAgainstPostgreSQL$' \
  -v ./internal/billing
```

Verified cases:

- Empty target inspection followed by pending/partial/paid graph insertion and
  exact persisted-content comparison, with mixed provider/manual collections.
- A different payer fails content comparison. Exact existing content is not
  adopted: another insertion still fails rather than overwriting it.
- A duplicate receipt number in the second collection rolls back the obligation,
  first collection and all later rows; conflict errors do not expose the number.
- A caller's downstream provenance-stage error rolls back the entire graph,
  proving it can compose with later Academy/mapping/journal stages atomically.
- Four concurrent attempts produce one winner and an exact, nonduplicated graph.
- Existing PostgreSQL receipt/allocation immutability rejects updates/deletes.
- An additional unexpected live transaction makes exact inspection fail.
- Pending/partial/paid writes emit zero outbox events.

Unit tests cover graph completeness, payment/transaction/allocation/receipt links,
money/snapshot differences, missing receipts, chronology, channel, duplicate IDs/
numbers, unrepresentable/submicrosecond dates, reordered source collections,
redacted graph formatting, integer comparison above 2^53 and equivalent time zones.

`make check` passes formatting, vet, OpenAPI validation, all tests and command
builds. The final full race-enabled PostgreSQL/Redis suite passes on local
ports 5435/6380 with package-level parallelism reduced:

```sh
GOFLAGS='-p=1' \
TEST_DATABASE_URL='postgres://kybern:kybern_local@localhost:5435/kybern_v2?sslmode=disable' \
TEST_REDIS_URL='redis://localhost:6380/0' make test-integration
```

An earlier default-parallel full run passed; a subsequent final run hit the
existing ten-second temporary-database setup deadline in unrelated packages.
The serialized rerun passed every package without increasing deadlines, skipping
tests or removing the four-writer Billing race. Billing passed in both runs.
The main database remains clean at version 40 and zero temporary test databases
remain. Real tests exercise durable SQL state rather than only mocks.
There is no new browser/API/CLI surface to verify in this increment.

## Boundaries and outstanding work

This adapter only owns Billing rows. Subject/payer IDs in Billing fixtures are
opaque domain references, not evidence of reviewed Academy enrollment linkage.
No authentic end-to-end V1 financial import is claimed by these tests.

The future orchestrator must supply fresh signed write authority, original evidence,
Identity/Academy relationship checks, stable mappings and immutable migration
provenance in the same bounded target transaction. A content match alone does not
prove an authorized replay. Installment/lock persistence and actual reissue-time/
delivery policy still need wiring before operator apply can be enabled.

Existing financial-plan CLI versions stay read-only. No schema/HTTP changes,
V1 edits, main-local-database writes, notifications or business role grants.
MIG-003 and MIG-004 remain In Progress; actual source-to-target financial
reconciliation and full migration completion remain outstanding. GitHub issue #71
and the PR record committed publication and exact-head CI evidence after checks.
