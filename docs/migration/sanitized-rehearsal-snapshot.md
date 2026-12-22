# MIG-006: synthetic V1 rehearsal snapshot starter

This is a functional starting fixture, not a masked production snapshot or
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

Verified 2026-12-22: clean V1 schema 32, one session and one attendance row, one
assignment with one file reference, and one student billing/payment row totaling
25,000,000 minor NGN units. The assignment inspection reported no invalid rows.
Refresh tokens and learner reset tokens were absent. Financial source checks
passed; external provider evidence and target reconciliation were not performed.

## Staging media prerequisite

The private staging bucket has all four public-access blocks enabled and defaults
to AES-256 server-side encryption. A create-only 80-byte synthetic S3 probe was
read back with the operator identity and matched SHA-256
`2cf09661769b9f5ec9cad522623a8dee6e009a432b14017cc2f017d72274531a`.
The probe remains at `legacy-imports/staging-acceptance/244-synthetic-20261222.txt`.
It is not a bound learner download.

The actual staging host's runtime IAM policy does not grant access to that
prefix; IAM simulation returned implicit deny for the exact object. Request a
reviewed Terraform change in the infrastructure repository: staging bucket only,
`s3:GetObject` only, narrow historical prefix, no write or list grant. Then run
the real Gateway download check with synthetic data and owner/non-owner sessions.
No IAM, deployment or production changes are performed by this starter.

## Before full rehearsal

Add representative coverage for remaining in-scope families, holds, and edge
cases. If real V1 distributions are needed, use a separately approved read-only
source or sanitized export; no raw dump may enter this workspace. Preserve joins
and financial reconciliation semantics while replacing identities, credentials,
tokens, contact fields, payment references, private URLs, media keys and free text
in a restricted environment. Reinspect the sanitized result and have its scope,
cutoff and fixture-only exceptions reviewed before calling MIG-006 complete.
Do not start production cutover; V1 remains authoritative for its cohort.
