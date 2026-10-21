# Historical capstones, graduation and alumni

## Purpose and boundary

Cohort 1 alumni and their private learning history remain in the V2 migration
scope. This document describes the Academy-owned **persistence adapter**. The
[signed CLI stage](capstone-history-cli.md) now composes it with source extraction,
reviewed holds, mappings, journal replay and read-only historical comparison;
neither component alone completes the full historical migration.
Do not invoke it directly against a live database or treat its test fixtures as
reviewed production evidence. MIG-003 and MIG-004 remain In Progress.

`academy.ImportLegacyCapstone` accepts an already reviewed `LegacyCapstoneGraph`
inside a caller-owned bounded transaction. As with the catalogue import port,
the orchestrator owns authorization, evidence verification, deterministic IDs,
legacy mappings and atomic journal receipts. The signed CLI implements that
composition; there is no HTTP import endpoint.
Reviewer existence is checked through a narrow Identity-owned lookup port, never
by reading Identity tables inside Academy. Formatting the graph redacts its
personal and learning-history payload; orchestration reports must remain aggregate-only.
All persistence uses existing migration-managed Academy tables. No DDL or manual
table creation is needed.

## Data preserved and rejected

- V1 retains one capstone snapshot, so import exactly revision 1. Do not invent
  prior revisions or prior reviews.
- `pending` maps to submitted; `needs_revision` maps to changes requested with
  nonempty feedback; `approved` requires a review of that exact revision and a
  matching graduation. The port accepts native states after source transformation.
- Approval actor and timestamp must be explicitly evidenced. V1's capstone row
  alone cannot prove either. Unknown or ambiguous evidence remains held; no
  synthetic administrator, guessed reviewer, or fabricated approval is supplied.
  Any timestamp fallback allowed by the field map must be separately reviewed
  and reported by orchestration, never silently applied by this adapter.
- Snapshot/revision/review/graduation enrollment, user, cohort and course must
  agree. An approver must exist in Identity and cannot be the learner. Historical
  attribution does not grant that person current graduation authority.
- Lock the existing enrollment and check its expected update timestamp, exact
  scope, activation chronology, active status and absence of a payment lock.
  Approved imports complete it at the evidenced approval time. Submitted and
  changes-requested imports do not complete it. Other enrollment states are held
  rather than silently reinstated, unlocked or rewritten.
- Alumni publication is optional even for approved work. The caller must have
  explicit source publication evidence (for example the matched V1 alumni row).
  Approval alone never auto-publishes a public profile.
- A supplied public profile must reference the exact graduation and approved
  project, use the canonical target cohort/course names, preserve a valid
  10–180-character lowercase hyphenated source slug and retain reviewed dates.
  Invalid or conflicting slugs fail; they are not silently renamed.
- Public output uses the existing curated alumni API response. Private review
  feedback, Identity IDs, enrollment IDs and contact details are not added to it.
  Assignment grades, attendance and other learning records are not public data.

## Atomicity and safe retries

Capstone, revision, review, graduation, enrollment completion and optional alumni
publication belong to one transaction. **Every returned error must roll back the
whole caller transaction**. The port must not be used from an autocommit pool;
its transaction type enforces that boundary.

Historical tables are insert-only. Unique keys reject an existing graph instead
of adopting it, and the enrollment row lock serializes competing imports. The
future signed CLI must resolve completed replays through exact immutable mapping
and journal provenance; calling this insert port again is not replay verification.
Later unpublication or other operational changes must never be reset by imports.
No graduation, review, access or notification outbox events are emitted. A later
normal administrative unpublication still emits its ordinary operational event.

## Verification

`TestLegacyCapstoneImportAgainstPostgreSQL` applies all real V2 migrations in an
isolated database and creates prerequisites through the normal application,
payment-confirmation and enrollment services. It verifies:

- submitted, changes-requested, private approved and public approved graphs;
- missing Identity approver, stale enrollment, wrong canonical names and payment
  lock rejection, plus rollback after a deliberately injected late failure;
- two concurrent transactions yielding exactly one import and one conflict;
- native learner history ownership, preserved review and completion dates;
- real loopback HTTP requests through production public alumni handlers returning
  the original slug and curated content, with no private fields;
- normal unpublication producing HTTP 404 and staying unpublished after a rejected
  re-import; no historical events or duplicate rows.

Focused race-enabled verification:

```sh
TEST_DATABASE_URL='postgres://kybern:kybern_local@localhost:5435/kybern_v2?sslmode=disable' \
  go test -race -count=3 -run '^TestLegacyCapstoneImportAgainstPostgreSQL$' -v ./internal/testsupport/integration
make check
make test-integration
```

The database URL supplies a test-database creator connection. The harness creates
and removes isolated databases; it does not import into the main local database.
These are synthetic fixtures, not proof that actual V1 alumni have migrated.

## Remaining Academy history work

The completion boundary is actual source data reaching the target with complete
coverage and explicit holds, not more standalone report-only increments:

1. Use the signed CLI with actual reviewed capstone/alumni evidence in the sanitized
   rehearsal. Missing reviewer/date evidence must still be recovered offline from
   trustworthy audit/export records or held, not invented by the command.
2. Persist the remaining historical sessions/recordings, attendance, assignments
   and grades, labs, discussions and notifications, reusing existing projections
   where available. Preserve private access and source dates; resolve catalogue
   recording/assignment blockers instead of stripping source fields.
3. Compose historical Academy stages with financial reconciliation and the
   Content/media work into a full sanitized rehearsal, then repeat it with zero
   unexplained discrepancies before controlled cutover.

No real V1 data, V1 repository, main local schema or production database was
modified by this increment. Media migration and public avatar publication remain
separate, evidence-gated work; they are not inferred from an alumni record.
