# Academy curriculum source inspection

```text
import-v1 inspect-academy-curriculum CUTOVER_RFC3339
```

Set `KYBERN_V1_DATABASE_URL` to a trusted pinned V1 snapshot. Cutover must be an
explicit nonfuture timestamp. No target connection or signing key is needed.
This command checks source content before a later signed curriculum/lifecycle
review; it never approves, imports or repairs curriculum.

## Scope and interpretation

The command reads all eleven `cohort_weeks` fields and parent cohort IDs/creation
times in one PostgreSQL repeatable-read, read-only transaction, after validating
the pinned clean version-32 schema. Its domain-separated SHA-256 checksum covers
those values, including transcripts, recordings, instructions and due dates.
Timestamps are UTC-normalized; raw text and the database's materials JSON text
remain represented in the checksum. `source_rows` counts weeks, not parents.
This snapshot is separate from the catalogue/cohort snapshot: it does not bind
parent names, schedules, course configuration, sessions or assignment submissions.

The aggregate report identifies:

- Invalid/noncanonical or repeated source IDs, absent parent cohorts, invalid
  week positions/titles and repeated positions within a cohort. The Academy
  domain supplies the existing 1–104 position and trimmed title bounds.
- Cohorts with no rows, and gaps in the observed valid positions (which must
  start at 1). Invalid/out-of-range positions also require review even when the
  valid subset is contiguous. No positions are renumbered.
- Missing creation times requiring the mapping contract's parent-cohort fallback,
  and missing update times requiring the effective creation-time fallback.
  Counters include attempted fallbacks; unusable fallback values still produce
  invalid-timestamp reasons. Present but invalid dates are not overwritten.
  Future creation/update dates and updates earlier than creation are invalid.
- Material entries with missing/invalid titles or HTTPS links, credentials or
  fragments in URLs, unexpected fields or ambiguous duplicate keys. Materials
  must be a JSON array with at most 100 entries; SQL/JSON null requires review,
  while an explicit empty array is valid. Invalid entries are counted individually
  within bounded arrays; oversized/invalid arrays have a row-level reason instead.

`invalid_weeks` counts each problematic row once. Reason counts can overlap;
duplicate reasons count occurrences after the first. Invalid material entry
counts are separate from the reason map. Cohort layout problems are separate
from row validity, so zero invalid weeks does not establish import readiness.
Invalid/duplicate parent IDs fail inspection because parent resolution would be
ambiguous; parent timestamp problems surface when required as a fallback.

Non-null transcripts (including empty strings) count toward archive review.
Nonempty recordings require later safe-URL and unambiguous-session checks.
Nonempty assignment instructions require later assignment-definition review;
the command does not inspect submissions, so this is not a complete count of
required assignment definitions. Every non-null due date requires review against
the signed cohort schedule; a future due date is not itself invalid.

No raw IDs, titles, URLs, transcripts, instructions or individual materials are
printed. The report always says `review_required`, even for clean or empty
sources. `curriculum_approved`, `archive_materialized`, `target_written` and
`full_migration_complete` remain false. The checksum is review evidence, not
proof of source authenticity or a durable archive.

## Bounds and verification

Before fetching content, the command rejects more than 10,000 weeks or parents,
week rows over 1 MiB, aggregate week JSON over 64 MiB, and oversized parent IDs.
Schema/dependency/scan/limit failures exit 1 without a partial report. Invalid
invocation/cutover exits 2. A successful inspection exits 0 even when it reports
content problems; that does not authorize an import.

Tests invoke the actual compiled CLI against isolated PostgreSQL with a
database-enforced read-only connection and an unusable target URL, compare source
fingerprints, and cover stable checksums, transcript/parent drift, invalid links,
gaps, empty cohorts, fallback counts, dirty/schema drift and input limits. An
additional local run uses the unchanged pinned V1 SQL migrations for the fixture.
No SQL migration or HTTP surface is added, so this is executable/database testing,
not browser verification.

The subsequent [signed review](academy-curriculum-review.md) binds the content
snapshot to new migration-time approval and instructor assignment decisions;
V1 does not contain that audit history. Remaining work must resolve flagged
source content and archive/session/
assignment decisions, then implement reviewed persistence. MIG-003 stays In
Progress; neither this command nor catalogue preflight grants instructor access.
