# Historical capstone and alumni operator stage

Connects the [Academy persistence port](academy-capstone-history-import.md) to a
repeatable, signed, rehearsal-only V1-to-V2 command. This does not complete
MIG-003, migrate other learning-history families, certify financial reconciliation
or authorize production cutover. Actual production records have not been imported.

## Commands

```sh
go build -o /tmp/kybern-import-v1 ./cmd/import-v1
/tmp/kybern-import-v1 inspect-capstone-history
/tmp/kybern-import-v1 validate-capstone-history REVIEW.json SIGNATURE.base64
/tmp/kybern-import-v1 apply-capstone-history REVIEW.json SIGNATURE.base64
/tmp/kybern-import-v1 reconcile-capstone-history REVIEW.json SIGNATURE.base64
```

Use `KYBERN_V1_DATABASE_URL`, `KYBERN_IMPORT_DATABASE_URL` and
`KYBERN_IMPORT_REVIEW_KEY`. Keep credentials, private reviews and signatures out
of Git and chat. The key is an independently trusted Ed25519 public key; the
signature file contains the base64 signature over the exact review bytes.

The source must match pinned V1 clean schema 32. Reads use a database-enforced
read-only repeatable-read transaction with UTC timestamps. The destination must
be clean **schema 55**, named `kybern_rehearsal_*` or `kybern_test_*`, never the main
`kybern_v2` database. This increment adds no DDL or new permission grants.

Current operator authority requires `identity.legacy_import.apply`,
`academy.legacy_enrollment.apply` (existing Academy historical-write authority)
and `academy.graduation.manage`. Apply locks authorization/affected tables, bounds
lock/statement/transaction waits and rechecks authority/expiry before success.
Revoked authority also blocks replay/reconciliation. Read-only commands do not
create journals or mappings.

## Signed review

Inspection emits aggregate counts/checksum, not private records. Prepare decisions
from a trusted restricted extract, not from this output. The checksum is evidence
of snapshot consistency, not independent authentication of the original source.

The review embeds the existing Config fields: version, scope, run/namespace/actor
UUIDs, pinned source commit/migration tree, source/target database names,
cutover/expiry dates, source row count and SHA256. Set scope to
`academy_capstone_history`, `target_schema_version` to 55 and `reviewed_at` between
cutover and now. Dates require PostgreSQL microsecond precision. Source count is
capstones plus alumni; relevant student fields affect the checksum, not that count.

Version **1** permits validation only. Explicitly signed version **2** permits
apply/reconciliation; no silent upgrade. Unknown/duplicate JSON fields, trailing
documents and edits after signing are rejected.

Provide exactly one decision for **every** capstone and alumni row (maximum 1,000
combined), including unresolved, malformed and orphaned records:

| Decision | Required fields |
|---|---|
| Capstone `import` | `source_id`, `disposition`, `evidence_ref`, `enrollment_id`, `expected_enrollment_updated_at` |
| Reviewed capstone | Additionally `reviewer_source_table`, `reviewer_source_id`, `reviewer_user_id`, `review_at`, `review_evidence_ref` |
| Alumni `publish` | `source_id`, `disposition`, `capstone_source_id`, `evidence_ref` |
| Either family `hold` | Only `source_id`, `disposition`, `hold_reason` |

Allowed hold reasons: `approval_evidence_missing`, `identity_unresolved`,
`enrollment_unresolved`, `invalid_content`, `invalid_publication`,
`ambiguous_relationship`, `publication_withheld`. Held records remain in coverage;
they are not discarded or implicitly imported. All-held reviews can be validated
but cannot create apply/reconciliation runs.

V1 `pending` becomes submitted, `needs_revision` becomes changes requested with
original nonempty feedback, and `approved` requires review and graduation. Import
only the single surviving revision. Unknown status, invalid required repository
URLs and contradictory chronology block import; sign explicit holds instead.

### Attribution is not invented

V1 capstone rows contain no reviewer or review date. An authorized human must
recover those facts from trustworthy audit/export records and attest to them
using the signed `review_evidence_ref`. This command **does not query audit logs
or independently authenticate external evidence references**. A reference in JSON
is not proof. Unrecoverable facts require holds. There is no synthetic approver
or automatic review-date fallback. Reviewer source references must resolve through
completed Identity provenance to an existing user distinct from the learner;
historical attribution never grants that person current authority.

## Destination and publication

The learner requires completed Identity, source-cohort catalogue and exact paid
enrollment import provenance, plus an Academy historical settlement receipt.
Native lookalikes are not adopted. Initial writes require the exact active
enrollment timestamp, no payment lock and valid activation/submission/review dates.

Publication requires a separate explicit alumni decision referencing approved work
for the same source student. Approval never auto-publishes. Display name comes
from recorded display name or first/last names, never email. Public social links
come from the alumni row. Unsafe optional URLs are cleared and counted; required
project links are not repaired. Canonical target cohort/course names replace stale
labels with a reported count. Source slugs are trimmed/lowercased and validated;
invalid/colliding slugs are held, never silently renamed.

Original dates are retained. Only a missing **alumni creation date** may use the
signed cutover date, explicitly enabled with
`use_cutover_for_missing_created_at: true` and counted. The flag is rejected when
a real source date exists. Unknown capstone creation dates remain held. Public
HTTP responses retain the existing curated field allowlist.

## Atomicity, replay and reconciliation

One transaction writes graphs, enrollment completion, stable UUID mappings and
immutable journal/checkpoint/completion. Late failure, expiry or conflict rolls
back everything. No historical notifications, roles, sessions, tokens, payment
records or outbox events are created.

Competing processes yield one commit and an exact replay or a fixed busy response;
retry busy with the same signed intent. Replay verifies exact mappings and
immutable history without resetting later submissions or unpublication. Source
snapshot changes or immutable target drift fail closed. A fresh signature may
renew **only expiry**, retaining the same immutable intent. Changed decisions need
a separately resolved migration plan, not adoption of already imported records.

Reconciliation is read-only and requires a completed exact run.
`historical_target_matches` covers only the imported historical subset; held
counts remain visible and `full_migration_complete` always stays false. Later
unpublication remains intact and returns HTTP 404. The report does not claim all
source rows were imported or that today's workflow state equals legacy state.

## Verification

The full-payment compiled-CLI fixture composes real Identity, catalogue, paid
enrollment and capstone imports. It checks v1/v2 separation, holds, source drift,
late failure/expiry rollback, competing processes, read-only validation/comparison,
expiry renewal, changed-intent rejection, revoked authority, immutable target
drift and preservation of unpublication. Real loopback HTTP requests through
production alumni handlers verify slug/content, private-field exclusion and 404.

Run `TestAcademyFullPaymentApplyCommandAgainstPostgreSQL` with the race detector.
`KYBERN_V1_TEST_MIGRATIONS_DIR` can point to the archived pinned V1 SQL migrations
to repeat against the actual schema, not only the generic malformed-data fixture.
Tests create/clean isolated databases. Run `make check` and
`make test-integration` before publication; V1 and main-local data stay untouched.
