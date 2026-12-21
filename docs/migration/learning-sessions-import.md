# Native historical sessions and attendance

This is one real import slice of MIG-003, not completion of migration or cutover.
It depends on the archive v2/catalogue v5 preservation increment (PR #239).
Source remains read-only; destination must be an isolated `kybern_test_*` rehearsal
database at clean schema **56**. Previously signed schema-55 approvals must be
reviewed and signed again. No command upgrades the main local database.

## Operator flow

The existing `KYBERN_V1_DATABASE_URL`, `KYBERN_IMPORT_DATABASE_URL` and trusted
`KYBERN_IMPORT_REVIEW_KEY` environment variables apply. Never commit secrets or
source-bound reviews containing private identifiers.

```text
import-v1 inspect-learning-sessions
import-v1 validate-learning-sessions REVIEW.json SIGNATURE.base64
import-v1 apply-learning-sessions REVIEW.json SIGNATURE.base64
import-v1 reconcile-learning-sessions REVIEW.json SIGNATURE.base64
```

Inspection returns a pinned-manifest snapshot digest and aggregate counts, not
URLs, learner identifiers, or class content. It reads all session/attendance rows,
week routing and recording fields, and relevant student/cohort routing in one
read-only repeatable-read snapshot. Inputs are bounded (1,000 rows per family,
1 MiB per row, 16 MiB overall). A review covers at most 1,000 decisions total.

The exact signed JSON uses `scope: academy_learning_sessions`, shared Config
fields, `target_schema_version: 56`, `reviewed_at`,
`schedule_tolerance_seconds` (0–3,600), and complete arrays `sessions`,
`attendance`, `week_recordings`. Review version 1 permits validation only;
version 2 explicitly permits apply/reconcile. All commands recheck current actor
permissions: `identity.legacy_import.apply`, `academy.legacy_learning.apply`,
and `academy.session.manage`. The new import permission is **unassigned** by
default, including for administrators.

Each family must include one decision for every source row; week decisions cover
every nonempty raw week recording URL. `hold` requires a recognized `hold_reason`
and no import fields. Allowed reasons are `identity_unresolved`,
`routing_unresolved`, `missing_evidence`, `invalid_source`, `not_historical`,
`locked_recording`, `invalid_media`, `ambiguous_relationship`. Holds remain visible
in aggregate reports and never become implicit deletion or publication. An all-held
review may validate, but cannot create an apply journal.

Session `import` requires `source_id`, `duration_minutes` (15–720), `evidence_ref`
and `creator` evidence. Actor evidence includes `source_table`, `source_id`,
`user_id`, `evidence_ref`; the target user must match a completed Identity import
and existing legacy-subject receipt. A modern administrator is not silently
credited as the original instructor. Existing completed catalogue mappings must
resolve the exact approved week/course/cohort relationship.

Schedule projection prefers `scheduled_at`, falling back to `session_date`.
Differences above the signed tolerance require `accept_schedule_difference`.
Every imported session must have ended before the snapshot cutover and fit the
cohort window. A stale `scheduled`/`live` source status requires explicit
`accept_derived_completed`; it is never assumed to be historical solely because
someone signed a duration. Missing/invalid/late creation time requires
`use_starts_at_for_invalid_created_at`. Reports count timestamp fallbacks.
Unknown meeting URLs remain absent, not fabricated. Nonempty unsafe URLs block.
V1 reminder/status/visibility fields participate in the source digest; this slice
does not replay reminders or claim preservation of notification delivery history.

Recording decisions are nested under session imports. A nonempty source URL
requires `publish` or `hold`. Publication needs an independently attributed
`publisher` and `published_at` within the historical window; it is forbidden for
locked sessions. Native URL validation requires secure HTTPS. Week recordings
may `alias` the exact already-published URL on the reviewed session in the same
week. A distinct week URL may `publish` only when the source week has exactly one
session; ambiguous relationships must be held. Original external links are not
fetched by this command, and `media_bytes_verified` remains false.

Attendance imports require `enrollment_id` and `evidence_ref`. Both Identity and
paid-enrollment mappings must be from completed prerequisite runs, the enrollment
must carry its historical settlement receipt, and student/course/cohort routing
must match. Preserve the surviving source join instant as first/latest/creation/
update evidence; do not invent missing repeat joins. NULL joined time requires
explicit `use_session_start_for_missing_join`. Joins must fit the normal 15-minute
early window, precede session end, follow enrollment activation, and respect later
completion/disqualification/cancellation boundaries.

Apply uses bounded transactional locks, a stage advisory lock, immutable source
intent, the import journal and deterministic mappings. It inserts rather than
adopting existing native rows, commits the complete graph or nothing, and emits
no live notifications, roles, payment changes or enrollment transitions. Replay
requires matching mappings, original receipts and original native evidence;
current authority is still required. Reconcile is read-only. Freshly signed
expiry extensions do not change immutable intent. Source drift, conflicting
target rows and extra same-run mappings fail closed.

## Completed learner read path

```text
GET /v1/academy/enrollments/{enrollmentID}/history/sessions?limit=20&offset=0
```

Regular authenticated sessions only; applicant sessions do not qualify. The caller
must own an active or completed enrollment without a payment lock. Other owners
and ineligible enrollments return 404. This does not change `Enrollment.CanAccess`
or any live join, submission, curriculum mutation, or course lifecycle gate.

The private no-store page returns receipt-backed sessions (`id`, `title`,
`startsAt`, `endsAt`, `sourceCutoverAt`, published `recordings`) and only the
caller's `firstJoinedAt` when available. No meeting links, author/user IDs,
other learners, review evidence, grades or public alumni data are returned.
`sourceCutoverAt` identifies the imported snapshot, not continuous V1 sync.
The response uses one bounded session query and one batched recording query.
Limits: 1–100 sessions; offset 0–100,000. The OpenAPI contract is authoritative.

## Schema and verification

Migration 56 adds immutable session/attendance provenance receipts and narrowly
allows receipt-backed historical inserts for completed cohorts/enrollments.
Normal inserts still require live scope and valid meeting URLs; triggers are
never disabled. Empty-schema down/up restores the live rules. Down refuses to
erase provenance once receipts exist; roll back an isolated rehearsal by
discarding that approved rehearsal database, not by deleting historical evidence.

Tests exercise real PostgreSQL, compiled CLI composition after genuine Identity/
catalogue/payment/capstone imports, replay, read-only validation/reconciliation,
source drift, permission revocation, explicit recording aliasing and a real
loopback HTTP server serving migrated rows. Session verification is a test seam in
that HTTP fixture; router, middleware, ownership queries and data are production
code. Separate native tests cover completed-cohort imports, receipt immutability,
transaction rollback, unchanged lifecycle/outbox and rejected ordinary live writes.

## Remaining work and coexistence

This slice does **not** finish assignment/submission/grade history, remaining
learning families, private object copying/checksums, or full-source rehearsal.
Reports deliberately keep `full_migration_complete` false. Reviewed external
recording links are distinct from verified copied files.

V1 and V2 may run side by side. V1 remains authoritative for its existing cohort
until an explicit handoff. Rehearsal snapshots are frozen; no bidirectional sync,
production writes, duplicate webhook ownership or automatic V1 shutdown occurs.
A later fresh snapshot/delta plus reconciliation must precede an ownership handoff.
