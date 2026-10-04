# MIG-003 separately signed financial write-proposal intent evidence

Internal review boundary only; no apply, source transformation, journal/replay or
role grants. No schema/API changes; clean target pin remains 43. MIG-003/MIG-004
remain In Progress.

Added separately signed proposal scope with exact enrollment/version-3 financial
plan byte hashes, same trusted key and source/target/actor/namespace/cutover
bindings, explicit per-student proposals/holds and versioned proposal digests.
Existing read-only signatures cannot be upgraded. Candidate proposals reject
held prerequisites/receipts and unconfirmed initial payment. Proposal digest
intentionally differs from actual native graph provenance: real receipt reissue
time must be recorded at actual import, not guessed or pre-signed.

The compiled CLI verifies eleven bounded artifacts and freshly repeats source,
target, imported Identity/catalogue mapping and current review authority checks
without writes. This is not an apply permission or future write lease. Aggregate
reports retain false apply/write/full-completion flags and omit private content.

Tests cover wrong/mixed keys, tampering/exact bytes, source/namespace/actor/target
substitution, expiry/order, missing/duplicate/unknown rows, held prerequisites,
receipt holds, old scope/version, JSON ambiguity and redaction. The real CLI
journey follows actual Identity/catalogue imports with no synthetic mappings;
read-only PostgreSQL URLs, source/target fingerprints, repeated validation,
revoked enrollment authority, source drift, proposal/byte substitution and held
student coverage prove this command changes no operational records.

Fixture fixes preserved invariants: the signed unit plan uses the existing exact
100-kobo settlement amount; the integration fixture explicitly includes its
second held source student rather than omitting that unresolved record.

Final local verification passed:

- `make check`: formatting, vet, OpenAPI validation, unit tests and all builds.
- Three repeated race-detector runs of the intent contract and compiled
  PostgreSQL financial-plan/intent CLI journey.
- `make test-integration` with real PostgreSQL 17 on port 5435 and Redis on
  port 6380, including the race detector.
- Compiled CLI journey against the archived pinned V1 SQL migration schema.
- `git diff --check`; main database remains version 40 with `dirty=false`,
  and zero `kybern_test_%` databases remain after the tests.

All test databases were isolated. V1 and unrelated main-checkout changes were
left untouched. There is no new HTTP/browser surface; real compiled CLI tests
exercise this operational command rather than substituting a unit-only check.
Exact published-head CI is recorded separately in the pull request and issue.

See [contract](../financial-write-intent.md) for remaining prerequisites before
actual migration apply is enabled.
