# Read-only assignment, submission and result import

This implements persistence and the private learner read path for the previously
approved `read_only_legacy` policy. It continues MIG-003; it does not claim media
bytes were copied, all learning families migrated, or the full rehearsal finished.
Main includes the session-history prerequisite through merged PR #241 (`3920d8a`).
The reviewed isolated import target is now clean **schema 57**; older target
approvals need fresh review/signatures. Main local is not migrated automatically.

## Why separate history tables

V1 did not preserve original authors, graders, grading instants or a reliable pass
threshold. Reconstructing a live V2 assignment/grade would manufacture those facts.
Migration 57 therefore creates immutable `academy.legacy_assignment_definitions`
and `academy.legacy_assignment_results`, bound to real native curriculum routes,
enrollments and import provenance. They are not writable through live assignment,
submission or grade APIs and do not affect modern grade calculations.

The fixed original projection is retained as JSONB source evidence: NULL versus
empty values, whitespace/Unicode, timestamps, submission repository/comment,
recorded outcome, score, feedback and opaque source file references. JSON object
key order is not significant. Source timestamps remain source facts; current
review/import times are separately recorded provenance. A `passed` result with
score 40 stays `passed`/40, and a `failed` result with score 90 stays `failed`/90.
Missing feedback stays NULL. No graders, grading dates, openings or thresholds
are invented; no historical events, notifications, roles or payments are created.

## Signed operator flow

```text
import-v1 inspect-academy-assignments CUTOVER_RFC3339
import-v1 validate-assignment-history-import REVIEW.json SIGNATURE.base64
import-v1 apply-assignment-history-import REVIEW.json SIGNATURE.base64
import-v1 reconcile-assignment-history-import REVIEW.json SIGNATURE.base64
```

Existing `KYBERN_V1_DATABASE_URL`, `KYBERN_IMPORT_DATABASE_URL` and separately
trusted `KYBERN_IMPORT_REVIEW_KEY` apply. Source connections are read-only;
destination must be an isolated `kybern_test_*` rehearsal database, never the
main local or production database. Keep reviews and signatures in private
operator custody; never commit source identifiers, file keys or credentials.

Use the existing [assignment-history review](academy-assignment-history-review.md)
shape with common Config fields and:

- `version: 2`, `target_schema_version: 57`, zero/omitted `batch_size`.
- `scope: academy_assignment_history_review`, `policy: read_only_legacy`.
- Exact inspection `source_database`, submission `source_rows`, full projection
  `source_sha256`, cutover, actor, namespace and a new run ID.
- `reviewed_at` after cutover, before expiry and not in the future.
- Complete `definitions` and `submissions` arrays with `source_id`, bounded opaque
  `evidence_ref` and explicit `preserve_as_recorded: true`.

V1 signatures still permit validation only, never apply/reconcile. V2 accepts at
most **1,000 definitions plus submissions combined** in one atomic run, under the
existing 2 MiB review limit. The source inventory retains its existing per-table
10,000-row, 1 MiB per-row and 64 MiB overall bounds. Larger imports are blocked,
not silently split or skipped; they require an explicitly designed batch extension.
Zero submissions are supported when at least one complete definition exists.

All source decisions must match the complete hashed projection. Existing review
checks still reject missing instructions/due dates, incomplete definitions,
unknown results, terminal results without a 0–100 score, pending results with a
score, repeated student/week submissions, unsafe repositories, unresolved routing,
missing submission instants and incoherent chronology. Late submissions are
preserved and counted, not backdated. There is no fallback or score override.
File references remain opaque original evidence; no network fetch is performed.

Current permissions are rechecked under bounded locks at apply and before commit:
`identity.legacy_import.apply`, `academy.legacy_learning.apply`,
`academy.cohort.administer`, `academy.assignment.manage`, and
`academy.legacy_approval.record`. None is newly granted by migration 57.

Each definition requires completed native catalogue week/course mappings and the
exact approved curriculum relationship. Each result additionally requires
completed Identity and paid-enrollment mappings, the legacy-subject receipt and
historical settlement receipt. Native enrollment/user/course must match; submission
time must follow activation and respect completion/disqualification/cancellation
boundaries. Later suspended/ended state is not reset, and imports never grant access.

Apply uses stage advisory locks, bounded table locks, deterministic IDs, the import
journal and immutable provenance. It inserts, never adopts an existing lookalike.
Any failure rolls back the definitions, results, mappings and journal together.
Replay/reconcile require exact original evidence, provenance and mappings, including
same-run mapping counts; current source digest and permissions still matter.
Freshly signed expiry renewal preserves immutable intent; changed decisions do not.
Validate/reconcile are destination-read-only. CLI output contains aggregates only.

## Private learner API

```text
GET /v1/academy/enrollments/{enrollmentID}/history/assignments?limit=20&offset=0
```

Regular authenticated session only; applicant sessions do not qualify. Exact
enrollment owner with active/completed status and no payment lock is required.
Ineligible or other-owner requests return 404. No new live participation rights
are granted. The read uses a consistent read-only snapshot, one eligibility query
and one joined page query; no N+1 per-result reads. Limit 1–100, offset 0–100,000.

The private no-store response contains original title/instructions/due date,
native `curriculumWeekId`/`weekPosition` (ordered by curriculum position, not UUID),
`sourceCutoverAt`, `readOnly: true`, and only the caller's optional result:
status, nullable score/feedback/comment, safe repository URL, original submitted
instant, and whether it was late. `historicalAttributionKnown` remains false.
`filesStatus` is `none` or `not_migrated`: the latter is explicitly not a download
link or media-integrity guarantee. No source IDs, object keys, other learners,
review references, importer IDs, fabricated graders or grading times are returned.
Render original free text as text, not unsanitized HTML. OpenAPI defines the shape.

## Schema lifecycle and evidence

Empty schema-57 down/up is reversible. Once historical rows exist, down refuses
to erase them; normal migration dirty-state safeguards are not bypassed. Rehearsal
cleanup discards only its approved isolated database, never production history.

Tests cover native result policy (including independent scores/outcomes and NULL
feedback), old-signature write denial, v2 schema pinning, signed expiry renewal,
and immutable intent. Real compiled CLI journeys run after genuine Identity,
catalogue, paid-enrollment, graduation and session-history imports, both with the
generic fixture and the actual pinned V1 SQL schema. They verify late failure
rollback, exact source retention, replay/reconciliation, changed-source/decision
and revoked-permission rejection, immutability, no live assignments/grades/events,
populated downgrade refusal and private loopback HTTP ownership/pagination reads.
The HTTP fixture stubs session verification only; production middleware, router,
use case, queries and migrated records are real. A separate valid ordinary-
enrollment fixture verifies payment-lock denial without violating the historical
full-payment receipt's financial invariants.

V1 is unchanged. Both systems may run side by side; this enables no automatic
cutover, source mutation, synchronization or duplicate billing ownership.
Verified media copying/linking, remaining learning coverage and a full frozen-
snapshot rehearsal remain required before closing migration work.
