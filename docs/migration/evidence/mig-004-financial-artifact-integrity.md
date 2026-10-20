# MIG-004: original financial evidence integrity

The `verify-financial-artifacts` command verifies the actual private original
bytes named by signed version-4 payment and fee evidence digests. It requires
the existing trusted signature and source/reviewer permissions, validates the
source and current authority before reading files and again before reporting
success, and reports aggregate distinct artifact/byte counts only.

Files are streamed from a confined private directory, with regular-file,
mode, size, digest and replacement checks. Shared payment/fee originals are
hashed once. No originals, hashes, paths or locators are logged. The filesystem
and both databases remain unchanged by verification.

The real compiled CLI fixture uses the existing signed duplicate-reference
composition and real Identity/catalogue imports. It verifies four selected
payment/fee bindings represented by three original files, unchanged replay,
missing and modified originals, file/directory permissions, file/directory
symlinks, revoked authority and source drift. Database and filesystem
fingerprints are compared on each invocation. Focused file tests cover empty
and oversized files, remaining aggregate-byte limits, invalid names,
cancellation and generic errors. Unsigned, earlier-version and empty reviews
cannot claim original-byte verification.

Final local verification on 2026-10-20 passed `make check`, the complete
race-enabled `make test-integration` suite on PostgreSQL 5435 / Redis 6380
(V1-import package 123.443 seconds), and the real compiled-command journey
`TestFinancialPlanReviewCommandAgainstPostgreSQL` against pinned V1 SQL
(17.845 seconds). The source SQL tree is
`7963bd08d15a4603fd9a97c52ca65ae7fdfd3f30` at commit
`8bcdc5248d998eeca681d3adf424e8693ebc5c7b`, copied read-only into a temporary
directory. The old same-ledger duplicate fixture violated V1's unique-reference
constraint; it now uses an explicitly reviewed cross-ledger alias, preserving
the actual schema constraint and the original signed-disposition coverage.
Main local remains clean schema 50; isolated targets use schema 55.

This closes the gap between signed hash metadata and locally available
matching original bytes. It does not authenticate an export's external origin
or interpret its records. Finance must still perform those checks; overall
financial reconciliation, import and cutover flags remain false. MIG-003 and
MIG-004 remain In Progress.
