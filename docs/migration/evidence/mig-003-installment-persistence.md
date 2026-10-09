# MIG-003 historical Billing installment persistence evidence

Scope: internal domain adapter and tracked migration 42 following merged #198/41.
No operator apply, source-to-native transformation, Academy payment-lock persistence
or parent migration completion is claimed.

Real PostgreSQL coverage verifies pending/sub-initial/active/paid graph persistence,
uneven schedules, exact inspection, no existing-row adoption, caller-journal rollback,
last-proof failure rollback, four racing writers with one winner, proof immutability,
missing activation causation rejection, activation mutation/event substitution refusal,
later-state mismatch without repair and populated destructive-downgrade refusal.
The actual live installment handler also activates an imported pending plan after
a genuine later settlement/ledger/outbox event, retaining its initial receipt.

Unit coverage includes wrong amounts/currencies/links/sequences/status/dates,
missing/duplicate rows, timestamp precision, future lifecycle, fabricated event,
redaction and canonical same-instant digest comparison. Full migration tests check
empty down/up and presence/removal of provenance functions/table. Existing Academy
populated downgrade tests include migration 42 before refusing removal of 41 proof.

`make check` passes formatting, vet, OpenAPI validation, tests and command builds.
The complete race-enabled PostgreSQL/Redis suite passes with `GOFLAGS=-p=1 make
test-integration`, including real HTTP/CLI flows. Package serialization is local
only; CI parallelism, assertions, deadlines and test coverage are unchanged.
Final installment/persistence/live-handler regressions pass three repeated race
runs. Existing Identity-role/Academy-approval/Workforce-import CLI and schema-guard
regressions pass with source fixtures built from archived V1 version-32 SQL; this
does not independently authenticate source custody or certify new transformation.

Early verification found two test-fixture issues: a cutoff too close to the live
database clock, and random UUID suffixes incompatible with an existing fixture's
ASCII increment helper. The fixtures now use an explicit past cutoff and valid
fixed prefix. Production future-snapshot/UUID constraints remain unchanged.

Main local database remains clean version 40; zero temporary test databases remain.
Exact publication commit and final CI are recorded in the PR discussion after
verification. Tests use isolated databases on local Compose PostgreSQL 5435
and Redis 6380; the main local database and V1 remain untouched. No new browser
surface exists; full-suite existing HTTP/CLI journeys supplement actual durable
SQL/event-handler verification. Parent MIG-003/MIG-004 remain Open / In Progress.
