# Reviewed unpaid application rehearsal

This increment imports application/profile pairs for **already imported and
explicitly resolved Identity subjects**, not enrollments. V1 stores no
cohort/course on either `cohort_applications` or `waitlist`; never infer a route
from the newest open cohort. CMP, V1 and the normal signup API are unchanged.

## Supported outcomes and holds

- An old submitted `Pending` application becomes `expired`, preserving original
  names, phone, role, learning goal, experience and nullable laptop response.
  Original creation/submission time is retained; expiry is the signed cutover.
  It does not reserve a seat or preserve an unverifiable payment window.
- A truly unpaid waitlist row becomes a draft. The reviewer supplies first/last
  names that reconstruct the original full name; uncertain names remain held.
  Missing form answers remain missing. Original joined/updated timestamps stay
  unchanged because this rehearsal sends no resume notice. Normal 30-day draft
  retention can therefore abandon old drafts. A launch-time refresh/notice
  requires a separately approved delivery step.
- `full` is the initial, changeable application payment-plan default, not proof
  of an order, tuition amount, charge or payment. Applicants choose their plan
  through the normal live application flow before checkout.
- Paid/unknown application statuses, deposits, nonzero/malformed waitlist totals,
  any waitlist transaction, existing student evidence/billing/history for the same normalized
  email, and payment-history/transaction references matching a submitted form
  block this unpaid path. This is intentionally conservative: review paid
  evidence through the existing financial path, never downgrade it to unpaid.
- Every source application/waitlist row needs one signed `import` or `hold`.
  Hold reasons: `identity_unresolved`, `paid_or_ambiguous`, `duplicate`,
  `invalid_profile`, `routing_unresolved`. Holds do not write a graph or alias,
  archive raw data, or claim resolution. The signed journal records their count.
- Application-only accounts are handled by the separate, explicitly signed
  [applicant Identity stage](academy-applicant-identities.md). Run and complete
  that stage first; this writer then requires its completed journal and explicit
  source-to-Identity mapping. This writer does not create or silently adopt
  accounts. Paid deposits, unresolved duplicate aliases/archives, and proven
  live payment windows remain separate migration work.

## Review and operator workflow

Use a trusted frozen V1 snapshot and an isolated `kybern_test_*` target at clean
schema **54**. Never point this writer at `kybern_v2` or a production database.
Migration52 adds `academy.legacy_application.apply`; migration53 adds
`identity.legacy_applicant.apply`, both without assigning them to any role. An
authorized operator must grant the relevant permission explicitly; a signature
alone is not authority. Down removes the permission/grants, not historical
journal evidence.

```text
import-v1 inspect-pending-applications
import-v1 validate-pending-applications REVIEW.json SIGNATURE.base64
import-v1 apply-pending-applications REVIEW.json SIGNATURE.base64
```

Use `KYBERN_V1_DATABASE_URL` (PostgreSQL-enforced read-only snapshot),
`KYBERN_IMPORT_DATABASE_URL` (isolated target), `KYBERN_IMPORT_REVIEW_KEY` (trusted
base64 Ed25519 public key). Protect JSON/signature files and private signing
keys. The public inspection emits counts and SHA256, never submitted values.

The review embeds the existing `Config`: version1, batch_size0,
scope=`academy_pending_applications`, a fresh run_id, approved namespace,
actor_id, pinned source_commit/migration_tree, source/target database names,
microsecond-precise cutover_at, expires_at, and inspection source_rows/SHA256.
Add reviewed_at between cutover and now, plus decisions:

```json
{
  "source_table": "waitlist",
  "source_id": "<original ID>",
  "disposition": "import",
  "source_cohort_id": "<reviewed V1 cohort ID>",
  "cohort_id": "<mapped V2 cohort UUID>",
  "course_id": "<mapped V2 course UUID>",
  "user_id": "<resolved imported Identity UUID>",
  "first_name": "<reviewed split>",
  "last_name": "<reviewed split>"
}
```

For submitted forms omit first_name/last_name; source fields are authoritative.
For a hold include only source_table, source_id, disposition=`hold`, hold_reason.
Maximum1000 decisions per atomic stage; larger inventories fail closed, not
silently truncate or split across incompatible snapshots.

Review deduplication using the mapping policy's paid/student/latest-submitted/
unpaid-waitlist priority. Import only the reviewed canonical unpaid row per
person/course; hold ambiguous/lower-priority rows. All matching normalized-email
users/students must already map to the chosen imported Identity user; missing or
conflicting mappings block writes. Current pending/active accounts may own an
application, but their address ownership is not inferred or changed. Suspended
accounts cannot receive a new import. Catalogue cohort/course mappings must
originate in the same existing catalogue run and the course must belong to the
reviewed cohort. Preflight is read-only and intended **before first apply**.

## Persistence and replay

Before any target writes, each invocation rescans source profiles plus account
and financial references in one bounded repeatable-read transaction and checks
the exact signed hash/count. Limits:10000 rows per queried source table,1MiB per
row,64MiB combined. Source version/columns must match the pinned V1 manifest.

Current permission, schema and Identity/catalogue provenance are rechecked.
Application, profile, two synthetic legacy mappings per imported row, journal
checkpoint and completion commit in one transaction. Original intent/source
proof lives in the existing immutable shared journal; no new provenance table
is needed. Table locks exclude conflicting writers; an advisory lock yields a
safe busy error for competing runs. Lock waits and execution are time-bounded.

Completed replay checks original mappings/run and exact graph contents. Live
form edits, expiry/reopen changes, retention or added enrollments/reservations
block replay without resetting them. Later Identity email/status/password
changes are preserved, not reactivated or overwritten. Replay still requires
fresh source, valid signature/expiry and current operator permission. A different
run cannot adopt a pre-existing graph or overwrite a mapping.

Reports contain aggregate imported/replayed/draft/expired/held counts only.
`notifications_sent` and `full_migration_complete` always remain false. No
Identity writes, credentials, roles, tokens, sessions, outbox events, seat
reservations, enrollments, payments, receipts or installment plans are created.
No HTTP endpoints changed, so there is no new OpenAPI contract or browser flow.
Verification uses the compiled operator executable against real isolated
PostgreSQL, not a mock HTTP endpoint.

The current rehearsal target is schema 54, including role-scoped invitations. Review bundles pinned to schema 53 must be renewed for the schema 54 target; this does not authorize any migration automatically.
