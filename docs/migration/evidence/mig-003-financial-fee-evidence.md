# MIG-003 explicit payment-fee evidence verification

Read-only prerequisite following merged PR #202. No schema, HTTP or public UI
changes; no apply or migration completion. Version-1 signatures retain their
original contract; missing fees remain unknown, never inferred as zero.
Version 2 requires exact integer fees and restricted audit references for every
source payment. Amounts remain gross allocations; fees are separately reviewed.

Contract/domain tests cover explicit zero/nonzero/gross-equal fees, unknown v1
fees, version mismatch/upgrade rejection, missing/null fees, missing/private fee
references, negative/over-gross values, altered bytes, ambiguous JSON, fractions,
strings, int64 overflow and redaction. Real compiled CLI tests cover Paystack,
manual and waitlist fee evidence, repeated read-only runs, signature substitution,
current permission revocation/suspended actor and unchanged database fingerprints.
The actual Identity/catalogue/financial-plan/signed-intent journey is repeated
with renewed fee evidence; no synthetic destination mappings are used.

Final local checks passed:

- `make check`: formatting, vet, OpenAPI validation, units and all command builds.
- Three repeated race-detector runs of the fee contract, real compiled payment
  evidence CLI and actual financial-plan/intent CLI journey on PostgreSQL 17.
- Full real PostgreSQL/Redis `make test-integration`, including the race detector.
- Compiled financial-plan/intent journey using archived actual pinned V1 SQL.
- `git diff --check`; main DB remains clean version 40 and zero temporary test
  databases remain after the full suite.

Approval-renewal tests reject old plan/intent hashes after adding fee evidence;
explicitly renewed bundles pass. Exact integer coverage extends above 2^53.
An expanded fixture initially omitted fees for its later-added held waitlist
payment and was correctly rejected. The fixture now includes explicit reviewed
fees for that collection; no coverage or production checks were weakened.

All databases used for verification were isolated. V1 and unrelated concurrent
main-checkout changes were untouched. No HTTP surface changed, so the compiled
operational CLI is the live verification surface, not a browser-only unit test.
Exact published-head CI is recorded in the pull request and parent issue.
MIG-003/MIG-004 remain In Progress.

See [fee contract](../financial-fee-evidence.md).
