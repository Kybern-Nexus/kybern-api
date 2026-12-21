# Signed review of completed legacy assignment history

User-approved policy (2026-09-25): completed legacy assignments and their recorded
results remain **read-only history**, with separate migration provenance. Do not
reopen them, automatically regrade them, invent attribution/timestamps, or fill
missing/conflicting evidence merely to fit the live assignment model.

This increment implements **read-only signed validation**, not persistence or a
student-facing history API. No tables, grades, mappings, notifications or import
receipts are written. The live V2 assignment and grade rules are unchanged.

That paragraph describes the original **v1 validation** contract, which remains
validation-only. The subsequent explicit v2 importer now persists immutable
history separately from operational assignments/grades; see
[assignment history import](assignment-history-import.md). It does not promote
old v1 signatures into write authority or reconstruct missing historical facts.

```text
import-v1 validate-academy-assignment-history REVIEW.json SIGNATURE.base64
```

## Explicit review

Use the common signed [import configuration](import-runner.md), with:

| Field | Requirement |
|---|---|
| `version`, `batch_size` | `1`, omitted/zero |
| `scope` | `academy_assignment_history_review` |
| `policy` | `read_only_legacy` |
| `source_rows`, `source_sha256` | exact submission count and complete `inspect-academy-assignments` projection checksum |
| `reviewed_at` | after cutover, not in the future, before review expiry |
| `definitions` | exactly one decision for every candidate week |
| `submissions` | exactly one decision for every source submission |

Each decision contains `source_id`, an operator evidence reference `evidence_ref`,
and an explicit `preserve_as_recorded: true`. Definition IDs are canonical V1
positive integer week IDs; submission IDs are canonical nonzero UUIDs. Missing,
false, duplicate, extra or mismatched decisions fail. Reviews are bounded to
2 MiB, at most 10,000 definitions and 10,000 submissions. Zero-submission history
can be reviewed if it has at least one complete assignment definition.

Sign exact JSON bytes with the separately trusted Ed25519 key configured through
`KYBERN_IMPORT_REVIEW_KEY`. Unknown/duplicate fields are rejected. There are no
fields for replacement scores, passing thresholds, historical graders/authors,
invented grading times, opening times or date overrides. Changed source snapshots
or expired reviews require fresh review.

`reviewed_at` identifies the present migration decision, **not** when the legacy
work was authored or graded. The signer must authenticate the named reviewer and
retain supporting evidence under authorized operator custody. Withhold assent
for unresolved conflicts; a signature is not permission to bypass missing data.

## Validation and authorization

The same bounded read-only source snapshot used by inspection supplies the
actual reviewed rows, not a later unbound query. Source schema, database, count
and checksum must match. Any inspection reason, missing instruction/due date,
unbacked due date or missing submission timestamp blocks the entire review.
Invalid submissions are never silently skipped or merged.

Every candidate requires existing week title/instructions, creation/update times
and due date. The timeline must be coherent and the deadline at or before
cutover. This is a completed-work path; ongoing work needs a separate migration.
Week timestamps remain source evidence, not invented assignment authorship.
Submission timestamps cannot precede week creation or exceed cutover. Late
submissions are preserved and counted, not backdated.

Academy-owned validators reuse existing content bounds and safe HTTPS repository
rules. Validation checks trimmed text as in the field mapping, but the checksum
binds original raw values. Nothing is written or truncated. Missing historical
feedback remains absent.

V1 stored scores and pass/fail independently. Preserve both as recorded: do not
judge a `passed` score of 40 against an invented 50-point threshold. Every terminal
result needs an existing score in 0–100 and explicit assent. Pending results with
scores, unknown outcomes and missing terminal scores block review. If historical
policy evidence contradicts a result, resolve it explicitly; do not silently
change either value. Unknown original grader/grading time remains unknown,
distinct from current migration review.

The isolated target must be clean schema 43 and the actor must currently hold
`identity.legacy_import.apply`, `academy.cohort.administer`,
`academy.assignment.manage` and `academy.legacy_approval.record`. Source and
target transactions are read-only. No role is granted. Authorization is an
observation, not a lock or future permission guarantee; eventual persistence
must recheck authority and source evidence.

## Report and remaining boundary

Success reports `history_review_validated_read_only`, aggregate definition,
submission, terminal-result, late-submission and file-review counts, and
`history_review_validated=true`. Output never includes source text, student IDs,
repositories, object keys, feedback or keys.

`historical_attribution_reconstructed`, `enrollment_verified`, `files_verified`,
`history_imported`, `target_written` and `full_migration_complete` remain false.
File references still need MIG-005 manifests; source cohort matches do not certify
enrollment. This is not durable approval or an import receipt. Existing catalogue
assignment/session blockers stay in place.

Persistence must store immutable legacy history separately from operational
assignments/grades, retain original evidence plus separate import/reviewer
provenance, enforce enrollment/course mapping and safe file access, and provide
atomic receipts/replay. Never relax live constraints to turn legacy rows into
fictitious newly authored/graded events. Synthetic fixtures approve no production
data. MIG-003 remains In Progress.

## Verification

Tests cover strict signatures/fields, attribution/score override rejection,
assent, timeline/content bounds and late-work preservation. The real CLI test
uses PostgreSQL-enforced read-only source **and target** connections and unchanged
fingerprints on success/repeat/failure. It exercises permission denial, source
drift, missing/uncompleted work, score/date gaps and suspended actors in both
CI and unchanged actual-V1-SQL fixture modes.
