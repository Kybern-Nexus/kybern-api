# MIG-006: offline synthetic V1 rehearsal snapshot

This is a synthetic rehearsal source, not a redacted copy of production data or
rehearsal sign-off. It uses the original V1 schema 32 at commit
`8bcdc5248d998eeca681d3adf424e8693ebc5c7b` (migration tree
`7963bd08d15a4603fd9a97c52ca65ae7fdfd3f30`). V2 baseline: merged #244,
`00bf20d`, schema 58.

## Build and verify locally

1. Create a new local database named `kybern_test_v1_rehearsal_<suffix>` and
   apply the pinned V1 migrations obtained from a read-only Git archive. Never
   point these commands at a shared or production database.
2. Run `psql -X -f docs/migration/rehearsal-v1-synthetic-seed.sql` against that
   disposable database. The seed requires the rehearsal name and clean V1
   schema 32 and replaces all public table rows except migration bookkeeping.
   All records are fictional; credentials are nonfunctional sentinels, addresses
   use `example.test`, and source payment and object references are placeholders.
3. With a private directory and umask 077, take a PostgreSQL custom-format dump
   with no owner or ACL statements. Record SHA-256, then restore into another
   fresh local test DB using `pg_restore --exit-on-error --single-transaction
   --no-owner --no-acl`. Keep the dump outside Git. Make the restored source
   available to the importer with a read-only connection.
4. Run `inspect-learning-sessions`, `inspect-academy-assignments`, and
   `reconcile-financial-source` with fixture cutoff `2026-02-01T00:00:00Z`
   where the command accepts a cutoff. Do not send messages or call payment
   providers using fixture data.
5. Run `psql -X -f docs/migration/rehearsal-media-inventory.sql` against the
   restored disposable source. Compare the aggregate output with that from
   before the dump. This inventory reads rows only; it does not fetch objects
   or URLs or produce a copy manifest.

The fixture retains one attendance row, one assignment submission and one
student billing/payment row totaling 25,000,000 minor NGN units. Payment
references are fictional; provider evidence and target reconciliation are
separate from source inspection.

Verification: restored the synthetic dump into a second disposable PostgreSQL
database. The aggregate inventory matched the pre-dump output exactly (12
references or findings). The restore reported schema 32, dirty=false, no refresh
or revoked tokens, and only nonfunctional credential sentinels. The read-only
importer found two sessions, one attendance row, one assignment with no invalid
submission rows, and one capstone. Financial source checks passed; provider
and target reconciliation were not performed.

## Fixture inventory and review decisions

The counts below are references or findings, not distinct objects.

| Family | Count | Rehearsal decision |
|---|---:|---|
| Assignment file | 2 | Map position 1 to the [local fictional document](rehearsal-media/synthetic-assignment.txt) for the isolated copy exercise. Hold position 2 as intentionally missing; never invent its bytes. |
| Session / week recording | 3 | One published-session link candidate, one locked session held, one ambiguous week reference held (two sessions on the week). Do not count the repeated URL as another object. |
| Thread / reply media | 3 | One object candidate, one link candidate, one invalid null element. Keep held until the discussion media policy and ownership are reviewed. |
| Learner avatar | 1 | Restricted archive only. Do not publish it on an alumni page. |
| Public profile avatar | 1 | Link review only, no automatic download. |
| Capstone architecture diagram | 1 | Review the capstone visibility separately; the fixture capstone is pending. |
| Curriculum material | 1 | Link review only, not an object-copy instruction. |

The report contains no source identifiers, keys or URLs. It intentionally
classifies explicit fields only; it does not scan prose, discover external URLs
or validate media bytes. An assignment copy decision still needs the exact
source row and position, reviewed bucket/ETag, physical length and SHA-256, and
signed authority per [assignment media copy](assignment-media-copy.md). A
synthetic source object can be materialized on an isolated rehearsal endpoint;
the local text file is not evidence of a V1 object.

[MIG-005](https://github.com/Kybern-Nexus/kybern-api/issues/73) records the
separate live staging verification: owner HTTP 200, another authenticated
learner HTTP 404, anonymous HTTP 401 on one synthetic private attachment.
That test did not inspect a V1 bucket or complete an import.

## Before full rehearsal

### Run the fixture-only import

Use the original verified PR #246 dump and a disposable local PostgreSQL
service. The test rejects other artifact digests and non-loopback DB URLs.
`pg_restore` must be on the path.

```sh
TEST_DATABASE_URL='postgres://kybern:kybern_local@localhost:5435/postgres?sslmode=disable' \
KYBERN_TEST_SYNTHETIC_REHEARSAL_DUMP=/path/to/verified/source.dump \
go test -count=1 -run '^TestOfflineRehearsalSnapshotAgainstPostgreSQL$' -v ./internal/orchestration/v1import
```

The test creates and drops both databases. It adds a fictional approved
capstone and alumni publication to the restored copy before freezing it. It
mints an ephemeral fixture signing key and signs the source- and target-bound
reviews. The compiled importer exercises Identity, encrypted week archive,
catalogue/curriculum, enrollment, fixture payment and receipt reconciliation,
capstone/alumni, sessions/attendance and assignments. The payment evidence is
simulated; no payment provider is contacted and the fixture match is not full
financial reconciliation. The original dump and live V1 are not edited.

The public alumni route is exercised over loopback HTTP. Assignment media uses
the real S3 SDK against loopback storage: one copied and bound file, one held
position with no object request, and `partially_migrated` in the learner
history. The owner receives the exact bytes, a different principal gets 404,
and an anonymous request gets 401. Session verification is supplied by the
test harness; no live login or AWS deployment is part of this run.

### Before a representative rehearsal

Use the [offline export intake checklist](representative-rehearsal-intake.md)
for the data owner handoff and actual media review.

Obtain a separately approved offline sanitized export
and a reviewed media inventory. No raw production dump may enter this workspace.
Preserve join and financial reconciliation semantics while replacing identities,
credentials, tokens, contact fields, payment references, private URLs, media keys
and free text in a restricted environment. Reinspect the result and have its
coverage, cutoff and exceptions reviewed before calling MIG-006 complete.
Do not start production cutover; V1 remains authoritative for its cohort.
