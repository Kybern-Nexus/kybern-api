# MIG-003 atomic Academy/Billing apply verification

## Implementation boundary

The explicit signed apply command now persists selected full-payment and
initial-installment-confirmed Academy/Billing graphs atomically, with stable
mappings and immutable run/domain provenance. The approved main baseline through
PR #210 is included; targets require clean schema 50 with fresh signatures.
No new migration, main-local migration, V1 edit or HTTP/frontend change is added.
See [operator contract](../academy-atomic-apply.md).

## Local verification (2026-10-11)

- `make check` passes formatting, vet, OpenAPI validation, unit tests and all
  command builds against the refreshed baseline.
- The final complete race-enabled `make test-integration` passes against
  PostgreSQL 17 on 5435 and Redis on 6380.
- Actual compiled CLI journeys cover full payment, initial installments and
  receipt reissue on both generic fixtures and actual V1 migration SQL archived
  from commit `8bcdc5248d998eeca681d3adf424e8693ebc5c7b`, migration tree
  `7963bd08d15a4603fd9a97c52ca65ae7fdfd3f30`, clean source version 32.
  Identity and catalogue provenance are created by their real import commands.
- Archived-schema race journeys pass twice each after main integration, and all
  three pass again after the linear-time source mapping index optimization.
- Two independent compiled operator processes concurrently apply each selected
  graph: one commits, the other verifies replay. Subsequent replay changes no
  target fingerprint and creates no duplicate enrollment/payment/receipt.
- A current held seat fills the cohort: Academy rejects insertion after Billing
  writes, and the complete domain/mapping/journal fingerprint remains unchanged.
  Tuition drift also fails closed without partial persistence.
- Missing/revoked dedicated permission, immutable-journal mutation and changed
  profile replay are rejected. Reissues equal the original actual run timestamp;
  historical issuance dates remain exact. Current authority is required on replay.
- V1 source, Identity role assignments and outbox fingerprints remain unchanged
  on every operator invocation, including initial apply.
- The newer baseline's instructor-revocation integration exposed mixed
  application/database clocks with transaction-start `now()`. Separate commit
  `84b9989` uses evaluation-time revocations bounded by the observed assignment
  time, preserving chronology without weakening constraints. Deterministic
  clock-skew/concurrent-revoke regression passes ten race-enabled PostgreSQL runs,
  followed by the passing full suite. No migration history is backdated.
- Final read-only local observation: main database version 50, dirty=false;
  zero `kybern_test_*` databases remain. No operational import was performed.

## Completion remains partial

The published final head, PR and exact-head CI results are tracked in issue #71.
Only this paid-graph writer increment is completed by these checks. Student
access/onboarding policy, pending applications, remaining adapters, full
destination financial reconciliation, media, representative snapshots,
rehearsals and cutover remain outstanding. MIG-003/MIG-004 stay In Progress.
