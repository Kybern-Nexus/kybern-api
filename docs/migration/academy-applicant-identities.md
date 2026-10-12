# Reviewed application-only Identity provisioning

This is a separately signed, atomic MIG-003 operator stage for V1 waitlist and
pending application rows that have no corresponding V1 `users`/`students`
principal. Run it before the pending-application graph writer. It creates only
a pending, unverified, passwordless Identity account and immutable
`auth.users` legacy-ID mappings. It does not assign roles, issue credentials,
create sessions, deliver messages, or grant Academy access.

## Review contract

Use the exact source snapshot inspected for the pending-application review and
an isolated rehearsal target at clean schema **54**. Every row in the bounded
waitlist/application inventory must appear exactly once in the signed groups,
including rows explicitly held and rows with pre-existing imported identities.
The signature binds the source count and SHA256, target, source-manifest pin,
actor, expiry, run ID, disposition, evidence reference, canonical row, and
complete source aliases. The runtime rescans application, waitlist, account,
student, and financial evidence before writing.

`create_pending` requires an explicit reviewer-selected canonical source row
and a complete group of source records sharing one normalized email. This is a
human-reviewed identity-resolution decision, not automatic email-based account
adoption. Existing V1 users/students, existing target principals/mappings,
paid or ambiguous evidence, invalid source rows, and unrelated records sharing
the address are never silently merged. Use an explicit `hold` group when the
review cannot safely resolve the person. Hold reasons are `existing_identity`,
`paid_or_ambiguous`, `invalid_source`, or `review_required`.

The review is a JSON `ApplicantIdentityReview` with the normal signed `Config`
fields, `target_schema_version: 54`, `reviewed_at`, and `groups`, for example:

```json
{
  "disposition": "create_pending",
  "canonical": {"table": "cohort_applications", "id": "<source-id>"},
  "sources": [
    {"table": "cohort_applications", "id": "<source-id>"},
    {"table": "waitlist", "id": "<source-id>"}
  ],
  "evidence_ref": "evidence/applicant-identities-review.csv-row-17"
}
```

Source references are `waitlist` or `cohort_applications`. Evidence references
are short, non-PII locators in the reviewer’s controlled evidence set. Protect
review JSON and signing material; never put applicant PII in evidence refs or
CLI output.

Migration 53 adds `identity.legacy_applicant.apply` without assigning it to a
role. Both this dedicated permission and the existing
`identity.legacy_import.apply` permission are required. A signature alone is
not authority; permissions are checked again inside the write transaction and
on replay. The operation holds a bounded advisory lock and serializes relevant
Identity and mapping writes.

## Operator sequence

```text
import-v1 inspect-pending-applications
import-v1 validate-applicant-identities REVIEW.json SIGNATURE.base64
import-v1 apply-applicant-identities REVIEW.json SIGNATURE.base64
import-v1 validate-pending-applications PENDING.json PENDING_SIGNATURE.base64
import-v1 apply-pending-applications PENDING.json PENDING_SIGNATURE.base64
```

The inspection is aggregate-only. Generate and sign the applicant review from
the inspected snapshot and authorized source evidence. Applicant provisioning
is atomic across all selected pending users, canonical/alias mappings, and the
immutable import journal. A late failure rolls back the entire stage. Exact
replay verifies existing principals and mappings and does not recreate or
reactivate an account. The later pending-application stage may use this
completed stage’s provenance for application-only source rows.

This stage never verifies email ownership or proves the address is currently
deliverable. Normal application resumption and future verification/password
setup still use the live Identity/email flow. It makes no production-cutover,
full-reconciliation, or MIG-003 completion claim.

The current rehearsal target is schema 54, including role-scoped invitations. Review bundles pinned to schema 53 must be renewed for the schema 54 target; this does not authorize any migration automatically.
