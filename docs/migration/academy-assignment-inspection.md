# Academy assignment source inspection

```text
import-v1 inspect-academy-assignments CUTOVER_RFC3339
```

This is a **read-only inventory**, not assignment approval, an enrollment check,
or an import. It requires only `KYBERN_V1_DATABASE_URL`; no target database,
review signing key, archive key or elevated V2 permission is used. Use an
authorized read-only account against a trusted immutable V1 snapshot. The
cutover must be explicit, nonzero and not in the future.

## What it reads

V1 `assignments` contains **student submissions**, not assignment definitions.
V2 needs a separate definition for every week with nonempty instructions or any
legacy submission. The inspector reads these fixed projections in one
repeatable-read, read-only transaction after checking the pinned clean V1 schema:

- Cohorts: ID and creation time.
- Curriculum weeks: ID, cohort ID, title, instructions, creation/update times,
  and assignment due date.
- Students: ID and cohort ID only—no names, contact details or credentials.
- Assignments: all ten submission fields, including original status, score,
  feedback, comment, repository reference and file-key representation.

It fetches no repository URLs or storage objects. A domain-separated SHA-256
binds the ordered raw JSON projections, including null versus empty content and
the student/cohort relationships. UTC is fixed for timestamp serialization;
the checksum is a source projection fingerprint, not the existing curriculum
checksum, proof of source authenticity, or a signed approval. Cutover is reported
separately and must be bound by any later signed review using this report.

Bounds: 10,000 rows **per projection**, 1 MiB per projected row, 64 MiB across
all four projections, 10 seconds per SQL statement and 30 seconds overall.
Oversized/schema-invalid/unreadable sources fail with no partial report.
Ambiguous parent identities (invalid or duplicate cohort/week/student IDs) also
fail; invalid submission IDs are counted without selecting a winner.

## Report interpretation

`snapshot.source_rows` counts submissions. Cohort, week and student counts are
separate. Source identifiers, text, URLs, feedback, object keys and credentials
are never emitted; output is aggregate metadata, reason counters and checksum.

- `definition_candidates`: weeks with instructions or referenced by submissions,
  even if those submissions have another problem. No source row is discarded.
- `submission_only_definitions` / `missing_instructions`: candidate weeks that
  need explicitly reviewed instructions; the tool does not fabricate them.
- `missing_due_dates`: candidate weeks without a due date.
- `due_dates_without_definition`: a due date exists but no instructions or
  submissions justify a definition. This is unresolved, not silently ignored.
- `repeated_student_week_rows`: extra rows after the first for a student/week;
  these are not automatically merged into revisions or graded twice.
- `invalid_submission_rows`: distinct rows with one or more identified ID,
  reference, cohort, status, score, timestamp or absent-artifact problems.
  Reason counters overlap; do not sum them to obtain a row count.
- `grade_review_rows`: every `passed`/`failed` submission, regardless of whether
  its score exists. All need reviewed grading provenance and threshold
  consistency. Missing terminal scores, scores outside 0–100, and scores on
  pending submissions are flagged. No passing threshold is guessed.
- `file_manifest_review_rows`: submissions with a nonempty, non-`{}` file-key
  representation. This is a conservative review count, **not file count or
  validation**; malformed representations still require review. File metadata,
  content type, size, checksums and availability belong to MIG-005.
- `submission_timestamp_fallbacks`: null submission times needing the documented
  migration-time fallback. This command records only the need, not a new date.

A due date not later than its week creation is flagged. Full due-date versus
cohort-schedule validation requires the separately reviewed V2 schedule and is
not performed here. A cohort match is not proof of a paid, authorized enrollment.
The existing curriculum inspection still owns curriculum structure validation.

## What remains before import

For completed work, the user-approved [read-only history policy and signed
review](academy-assignment-history-review.md) supersede plans to synthesize live
assignment/grading events. The following live-definition requirements apply only
to a separately reviewed ongoing-work migration, not legacy history.

All results remain `review_required`, even with zero diagnostic reasons or zero
rows. `definitions_approved`, `enrollment_verified`, `files_verified`,
`target_written`, and `full_migration_complete` are always false.

The next signed definition review must supply title, opening time, scoring and
artifact policy; resolve missing instructions/due dates and temporal conflicts;
validate all content against V2 domain bounds; and record explicit authorship
and migration provenance. Repository URL/text validation, outcome/threshold
consistency, grader identity and grading time are not certified by this inventory.
Do not manufacture historical assignment/grade events to satisfy V2 constraints.
Submission persistence additionally depends on exact enrollment reconciliation,
media manifests, mappings, atomic receipts and safe replay.

This increment does not relax the catalogue importer's assignment or recording
blockers, write grades, publish files, send notifications, change SQL schemas or
provide a student-facing HTTP endpoint. MIG-003 remains In Progress.

## Verification

The integration test builds and invokes the real executable with a PostgreSQL-
enforced read-only source URL and an intentionally unusable target URL. It checks
source fingerprints, privacy-safe output, stable/drifting checksums, definition
candidates, cohort mismatch, grade/timestamp issues, dirty/schema drift, row and
byte limits, and empty sources. Both the CI inventory fixture and unchanged V1
SQL fixture modes must pass. Orphan/duplicate cases use CI's unconstrained
fixture; real V1 foreign-key/unique constraints independently prevent those
shapes. Unit tests cover status/score/artifact/timestamp diagnostics.

Local verification on 2026-09-25 passed `make check`, full race-enabled
`make test-integration`, `make test-migrations`, and the additional compiled CLI
test using unchanged V1 SQL tree `7963bd08d15a4603fd9a97c52ca65ae7fdfd3f30`.
The normal local database stayed at clean schema 39 with zero approval rows and
no remaining temporary test databases. All inspected submission data was
synthetic. No operational V1 source or repository was modified. Publication and
exact-head CI evidence are tracked on issue #71.
