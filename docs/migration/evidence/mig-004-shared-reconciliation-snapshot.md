# MIG-004: one source snapshot during financial reconciliation

Financial target reconciliation previously opened separate source transactions
for financial and enrollment extraction. It now reads both signed datasets in
one PostgreSQL repeatable-read, read-only transaction, matching the importer's
existing source-snapshot behavior.

The real compiled-CLI regression holds an administrative table lock until the
financial reader has established its snapshot and is blocked on extraction.
The test then commits a change to a student's manual-lock state and releases
the table lock. The financial reader and later enrollment reader must both
retain the reviewed pre-change view. This is a controlled write by the test
administrator to an isolated fixture; the migration command remains read-only.

The regression failed against the previous implementation: financial source
verification passed while enrollment source verification failed after opening
its second transaction. With the shared transaction, the full-payment,
installment and receipt-reissue CLI journeys pass. The test confirms the
concurrent change actually committed, restores its fixture, and checks exact
source and target fingerprints. A second command starts while the source change
is committed and must reject that now-stale signed enrollment evidence.

Verification on 2026-10-20 passed `make check`, the complete race-enabled
`make test-integration` on PostgreSQL 5435 / Redis 6380 (V1-import package
121.642 seconds), and the three focused full-payment/installment/reissue CLI
journeys against the generic fixture and actual pinned V1 migrations. The final
pinned-SQL journeys passed in 37.142 seconds, including the second command's
stale-evidence rejection. The V1 migrations were copied read-only from commit
`8bcdc5248d998eeca681d3adf424e8693ebc5c7b`, tree
`7963bd08d15a4603fd9a97c52ca65ae7fdfd3f30`, into a temporary directory.
Current isolated targets use schema 55; main local remains clean schema 50.

This verifies consistency at one selected source instant. It does not freeze
the live V1 system, authenticate external financial evidence, or authorize
cutover. MIG-003 and MIG-004 remain In Progress.
