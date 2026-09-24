# Migration-time curriculum approval review

V1 does not contain curriculum approval or instructor-assignment audit history.
The agreed policy is to obtain **new administrator approval and instructor
assignments during migration**, not manufacture historical events. Original week
and material content timestamps remain source data; the new approval/assignment
timestamps must be visibly separate from that history.

This increment validates the signed decision and current eligibility only:

```text
import-v1 validate-academy-curriculum REVIEW.json SIGNATURE.base64
```

Use `KYBERN_V1_DATABASE_URL`, `KYBERN_IMPORT_DATABASE_URL` and the separately
trusted base64 Ed25519 public key in `KYBERN_IMPORT_REVIEW_KEY`. The whole review
is signed as exact bytes. Follow [key custody/signing](import-runner.md); an
actor UUID alone is not evidence that a person approved a curriculum. The
trusted signing process must authenticate the named administrator and retain
the referenced approval evidence. Version 1 remains read-only. Separately signed
version 2 permits [approval evidence recording](academy-approval-records.md),
not catalogue or instructor-assignment import. Separately signed version 3 is
reserved for the [atomic catalogue importer](academy-catalogue-import.md), which
requires matching recorded version-2 evidence and current authorization.

## Signed contract

Top-level fields are:

- `version`: 1 (read-only) or 2 (recording opt-in); `scope`: `academy_curriculum_review`;
  `approval_kind`: `migration_time`.
- `approved_at`: the actual migration approval time, strictly after source
  cutover, not in the future, and before the approval expiry.
- `catalogue`: the entire version-1 [catalogue review](academy-catalogue-review.md),
  including its actor, run, namespace, source/target, cutover, expiry, source
  checksum and every cohort/course configuration. Its nested fields are covered
  by this outer signature; no separate catalogue signature is required.
- `curriculum_rows` and `curriculum_sha256`: exact week count and lowercase SHA-256
  from [curriculum inspection](academy-curriculum-inspection.md).
- `approvals`: exactly one object per catalogue cohort, containing `source_id`,
  opaque `evidence_ref`, `confirm_instructor_assignments: true`,
  `approve_curriculum: true`, and `author_assignment_role`.

Both decisions must be present and true, not omitted defaults. The named
catalogue actor is the new approving administrator and proposed assignment
issuer. The catalogue lead instructor remains the lead; the author's explicit
assignment role must be `lead` if they are the same person, otherwise `assistant`.
There is no implicit author assignment or arbitrary role escalation. The
administrator cannot approve a curriculum naming themselves as its author.

The source must have valid, nonempty, contiguous curriculum content for every
cohort. Invalid weeks/materials, gaps, unknown owners, stale checksums or empty
cohorts block validation. Source timestamps are inspected, never rewritten.
Reviews are bounded to 2 MiB, 1,000 cohorts and 10,000 weeks, and reject duplicate,
unknown or trailing JSON. Historical `assigned_at`/approval fields are not
supported. Only version 2 with the separate recording permission authorizes
approval-ledger writes; neither version authorizes catalogue writes.

## Current authority and scope

The administrator needs all four current permissions:
`identity.legacy_import.apply`, `academy.cohort.administer`,
`academy.course.administer`, and `academy.curriculum.review`.

Both lead instructor and curriculum author must be imported Identity principals,
currently active and email verified, with `academy.curriculum.manage`. This is
stricter than the preceding reference-only catalogue preflight because the
decision now concerns **new** assignments, not identifying historical people.
The command creates no role assignments, invitations, employment or CMP grants.
Ineligible people must complete the existing Identity onboarding/role workflow;
the importer must not bypass it.

The report says `migration_approval_validated_read_only` and distinguishes
current `instructor_eligibility_verified` from `instructor_access_granted` (false).
It also keeps `historical_approval_reconstructed`, `approval_record_written`,
`target_written`, and `full_migration_complete` false. Approval validation does
not mean a durable approval has been recorded or a course published.

Routing and transcript archive counts, recordings requiring session matching,
assignment instructions and due-date review counts remain visible. These are
separate unresolved migration obligations; curriculum approval does not certify
archives, financial data, recordings or assignment definitions.

Use an immutable rehearsal source, not an operational database being edited.
Catalogue, content and current-eligibility checks use separate read-only
repeatable-read transactions. This is not an atomic cross-stage observation,
write reservation, login test, or guarantee that eligibility remains valid.
The future persistence step must bind the same decisions, recheck source and
target state under suitable locks, and atomically record the new approval and
assignments with migration provenance. It must not backdate them to V1 dates.
Source week/material timestamps must remain unchanged, with documented fallbacks
only where those original timestamps are null.

## Verification and remaining work

Tests execute the actual signed CLI against isolated PostgreSQL with enforced
read-only source/target connections and compare source/target fingerprints.
They cover pending/unverified and unauthorized owners, eligibility success,
repeated validation, later suspension, missing reviewer permission, source drift
and signed-but-invalid curriculum layout. Unit tests cover signatures, explicit
assent, self-review, roles, dates, source bounds and ambiguous JSON. The real CLI
also runs against a fixture built from unchanged pinned V1 SQL migrations.

The read-only command adds no HTTP surface; verification is CLI/database-based,
not browser-based. Recording now uses tracked migration 39, as described in the
[approval-ledger guide](academy-approval-records.md). Actual catalogue persistence,
archive handling and subsequent migration adapters remain pending; MIG-003
remains In Progress.
