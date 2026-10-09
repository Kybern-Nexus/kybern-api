# MIG-003: explicit signed apply authorization boundary

Implemented separately signed apply approval binding exact financial intent,
actor/run/source/target/namespace/cutover, transformation and schema 44. Existing
review/proposal signatures remain non-apply evidence. Migration 44 creates a
dedicated permission with no grants. Read-only validation cannot persist records,
grant roles, send events or mark migration complete.

Verification covers pure approval contracts, compiled CLI missing/revoked
permission and fingerprint checks, and PostgreSQL schema up/down/reapply including
removal of explicit grants. Existing provenance downgrade tests now reach their
original migration boundaries from version 44; fail-closed assertions remain.

Local verification passed: make check, three PostgreSQL race repetitions of the
compiled financial/apply approval journey and schema up/down/reapply, three
repetitions of populated-provenance rollback guards, and the corrected full real
PostgreSQL/Redis race suite. Exact pinned V1 SQL was recovered read-only from Git
objects (commit 8bcdc5248d998eeca681d3adf424e8693ebc5c7b, migration tree
7963bd08d15a4603fd9a97c52ca65ae7fdfd3f30); its compiled CLI compatibility passed.
No V1 checkout changes. git diff --check passes. Final-head CI/publication
evidence is recorded on the PR/issue only after completion.

Final main DB observation: version 42, dirty=false; zero temporary test databases
and zero new apply-permission keys. This work ran no main local migration (main
advanced independently of this isolated branch). Actual atomic writer/capacity checks, exact receipt issuance,
immutable journal/mappings/replay, roles, pending applications and reconciliation
remain pending. MIG-003/MIG-004 stay In Progress.
