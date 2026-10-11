# MIG-003 student-access increment verification

## Boundary

Separate signed `apply-student-access` operates only on an already completed,
exactly revalidated paid-graph import. It requires a new dedicated permission,
current prerequisite authority and the exact reviewed student-role catalogue.
It atomically persists silent student grants, immutable Identity receipts,
synthetic mappings and a separate journal; explicit holds grant nothing.
Pending/unverified/suspended subjects cannot receive new grants. Passwordless
eligible subjects are counted for normal setup; no password or onboarding token
is created. Replay retains later role revocation, expiry and account suspension.
See [operator policy](../student-access.md).

## Local evidence (2026-10-11)

- `make check` passes formatting, vet, OpenAPI validation, unit tests and command
  builds. Signature scope/version/trust, exact graph binding, duplicate/omitted
  decisions, role catalogue, expiry, privacy and unverified invocation are tested.
  Identity tests retain separate privileged versus student grant boundaries.
- Full race-enabled `make test-integration` passes on PostgreSQL17 port5435 and
  Redis port6380, including migration51 up/down/re-up. The new permission is
  unassigned after up; down removes an explicit test grant; re-up is unassigned.
- Real compiled CLI full-payment, installment and receipt-reissue journeys pass
  twice each with the generic CI fixture. These include explicit holds and two
  concurrent operator processes producing one grant and one verified replay.
- All three compiled journeys pass against actual archived V1 SQL from commit
  `8bcdc5248d998eeca681d3adf424e8693ebc5c7b`, tree
  `7963bd08d15a4603fd9a97c52ca65ae7fdfd3f30`, clean source32, target51.
  The final archived-schema journeys additionally prove an eligible subject
  cannot receive a grant before the paid-graph run is completed.
- Missing/revoked dedicated permission, pending accounts and substituted
  permission sets fail without changing role/provenance/mapping/journal
  fingerprints. Explicit all-held runs journal decisions without granting roles.
- Passwordless verified subjects report setup required. No source mutation,
  credential, one-time secret or outbox event occurs. Later revocation and account
  suspension survive replay without a new active assignment.
- Protected-downgrade tests previously assumed a fixed number of migrations.
  They now query the current version and target their specific protected
  migration (Billing42, Academy41/43, Identity profiles50). The complete rerun
  verifies the original protective assertions; production guards are unchanged.
- Read-only main observation confirms schema50, dirty=false, zero temporary
  test databases and no `identity.legacy_student_access.apply` permission.
- First published-head integration CI exposed an unrelated admin-notification
  assertion that sometimes selected an already-cancelled notice (equal event
  timestamps and random UUID ordering). Its purported mutation was then a no-op.
  The regression now always chooses a different valid kind; production
  immutability logic is unchanged. Ten repeated real PostgreSQL race regressions
  and make check pass after the correction. Final-head CI is tracked in #71.

No main local migration/import, V1 edit, HTTP/frontend change or production
cutover is performed. Publication/exact-head CI and review/merge evidence are
recorded in issue #71. MIG-003 and MIG-004 remain In Progress: pending
applications, remaining adapters, full reconciliation, cutover delivery and
full rehearsals are not claimed complete by this stage.
