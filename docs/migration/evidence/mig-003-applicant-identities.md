# MIG-003 applicant-only Identity provisioning verification

This increment adds a separate signed applicant-Identity stage for
application-only and waitlist-only source records. It creates pending,
unverified, passwordless accounts only; it does not send email, assign roles,
issue credentials/sessions, or grant Academy access. The dedicated migration53
permission is unassigned. Apply and replay require it together with
`identity.legacy_import.apply`.

Verification performed:

- Unit tests validate signed scope/schema/grouping/canonical/evidence rules,
  normalized-email grouping, source completeness against the fresh snapshot,
  exclusion of existing principals and paid applicants, and private-data
  redaction.
- The compiled `cmd/import-v1` binary was exercised against real PostgreSQL 17
  in isolated temporary databases. The test verified missing authority,
  read-only validation, atomic rollback on a late database constraint failure,
  one pending unverified account with no credential or role, canonical and
  alias mappings, exact replay, and authority revocation.
- Existing compiled pending-application tests still pass, including source
  drift, paid exclusion, replay, and preserving later account/profile changes.
- `make test-migrations` passed with reversible schema53 permission migration.

The main `kybern_v2` database was not targeted. MIG-003 and MIG-004 remain In
Progress; remaining migration adapters, full reconciliation, rehearsals, and
cutover are outside this increment.
