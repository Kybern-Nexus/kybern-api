# MIG-003 signed enrollment review evidence

## Increment

Adds `validate-academy-enrollments` with an exact-byte Ed25519 review for every
legacy student. Candidate destinations must match existing imported Identity
and Academy mappings; unresolved rows are explicitly held. Duplicate person/
course candidates, unsafe lifecycle assumptions and existing enrollment adoption
are blocked. This is an operator preflight and adds no HTTP or schema surface.

## Verification — 2026-10-03

- `make check` passed formatting, vetting, OpenAPI validation, all current tests
  and command builds.
- The complete CI-equivalent `make test-integration` PostgreSQL/Redis race suite
  passed locally on ports 5435/6380.
- The focused compiled-CLI PostgreSQL test passed with both the generic CI
  fixture and actual V1 schema materialized from pinned commit
  `8bcdc5248d998eeca681d3adf424e8693ebc5c7b`, migration tree
  `7963bd08d15a4603fd9a97c52ca65ae7fdfd3f30`.
- That test runs the existing Identity import, records signed catalogue approval,
  applies the catalogue importer, then invokes the new signed review with source
  and target connections enforcing `default_transaction_read_only=on`.
- Source and target fingerprints remain unchanged on every successful and failed
  invocation. Output contains no personal/source/account IDs, evidence references,
  emails, credentials or amounts; only the operator run ID and aggregate results.
- Coverage includes missing enrollment authority, exact review coverage, wrong
  user/course mappings, repeated review, stale source hashes, re-signed manual
  locks, probation/all-held decisions, current account eligibility/suspension,
  signature tampering, ambiguous/unknown JSON, unsupported write versions,
  duplicate destinations and unsupported completion assumptions.

## Remaining work

All candidates still require financial reconciliation. Review does not certify
payment evidence or lifecycle dates/reasons, create durable approval, import
applications/reservations/enrollments, grant student roles, or send messages.
The live student application flow remains unchanged. MIG-003 stays In Progress.
