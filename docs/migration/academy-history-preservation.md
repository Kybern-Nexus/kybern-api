# Preserve pending Academy history before catalogue import

This resolves a prerequisite blocker, **not the native learning-history migration**.
The V1 catalogue contains week recording links, assignment instructions and due
dates. Old catalogue v3/v4 correctly refuse these fields because they cannot
preserve them. Native history imports need the catalogue's week/course mappings,
so source data must be preserved before those later adapters can run.

## Explicit, separately signed versions

Existing signatures retain their existing meaning:

| Review | Allowed behavior |
|---|---|
| Archive v1 | Routing values and transcripts only |
| Catalogue v3 | No archive obligations; pending history fields block writes |
| Catalogue v4 | Archive v1 proof for routing/transcripts; pending history still blocks |
| Archive v2 | Adds exact pending week fields under the signed content policy below |
| Catalogue v5 | Requires archive v2 proof plus the signed deferral policy below |

Archive v2 requires `content_policy: "preserve_pending_academy_history"`.
Catalogue v5 requires
`deferred_history_policy: "preserve_pending_academy_history"` and the existing
`archive: {"run_id": "...", "sha256": "..."}` ciphertext proof. Older review versions
cannot enable either new policy. No old signature or environment setting is
silently upgraded. Merely changing the version without the required policy fails.

The separate recorded catalogue v2 approval must still match every catalogue,
curriculum, ownership, pricing, schedule and approval decision. Only the explicit
apply version, archive proof and deferral policy are added to its new signature.
Existing completed v3/v4 journal receipts are not upgraded or adopted as v5 runs.

## Preservation contract

Use the existing `archive-academy`, `verify-academy-archive` and
`apply-academy-catalogue` commands, trusted review key, separate archive encryption
key, private directory and isolated schema-55 target. No schema migration, new
table, privilege grant or HTTP import route is added.

Archive v2 preserves one record for every **non-NULL** occurrence of:

- `cohorts.telegram_chat_id`;
- `cohort_weeks.transcript`;
- `cohort_weeks.recording_url`;
- `cohort_weeks.assignment_instructions`;
- `cohort_weeks.assignment_due_date`.

Strings are not trimmed, sanitized or reformatted. Empty strings, whitespace,
Unicode and newlines remain distinct from SQL NULL. Due dates preserve the UTC
instant at PostgreSQL precision using canonical RFC3339 text. Future due dates
are preserved as source facts, not treated as new operational deadlines. Unsafe
recording URLs can be preserved privately for later review; they are **not**
published, validated as playable media, downloaded or copied to media storage.

Multiple fields for the same week are expected, but duplicate field records,
conflicting parent IDs, unknown entities/fields, invalid dates, count overflow
and oversized values fail validation. V2 permits at most 50,000 archive records:
10,000 cohort routing values plus four fields for each of at most 10,000 weeks.
The existing 64 MiB plaintext and source-inspection bounds remain enforced.

Catalogue v5 compares every archived entity, source ID, parent ID, field and value
against its already hashed source projection. Counts alone are insufficient.
Actor, namespace, source revision, databases, cutover, cohort/curriculum counts
and digests, signature, key binding, checksum, permissions and retention must
all match. Proof is checked before target work, under authorization locks and
before commit. Missing or expired proof blocks initial apply and replay.

## Retention and access are unchanged

The archive remains `restricted_migration`, accessible only to migration
administrators through the private OS directory/account and separately held key.
Directory mode remains 0700 and file mode 0600. Encryption uses the existing
implementation unchanged. No decrypted source content appears in command output.

Retention is still **180 days from the signed creation timestamp**. Verification
or replay never extends it. Purge is refused before the deadline and supported
after it, including v2 archives. Do not regenerate archives to reset retention.
Filesystem storage and the database remain separate systems: a successful proof
check is not a permanent storage lease. Apply the existing protected-storage,
backup-expiry and key-custody operational requirements.

Do not treat this receipt as permission to delete V1, discard the trusted source
snapshot, or cut over with missing learning history. Source custody must support
the remaining native imports and full rehearsals under the approved migration
plan; temporary archive preservation is not a substitute for those imports.

## Output and next work

Archive output adds `recording_rows`, `assignment_rows` and `due_date_rows` counts.
These count preserved non-NULL fields, including empty strings. Existing transcript
and routing counts retain their meaning.

Successful catalogue v5 output includes `archive_proof_verified=true` and
`deferred_history_fields_preserved`. Existing nonempty recording/instruction and
non-NULL due-date review counts remain visible. `learning_history_imported=false`
and `full_migration_complete=false` remain explicit. Failed proof never reports
successful preservation. Native catalogue rows, mappings and journal receipts
still commit atomically; later course edits and instructor revocations survive
safe replay. No historical outbox events or notifications are emitted.

Next is native historical sessions/recordings and attendance, then assignment
definitions/submissions/grades and remaining Academy history. Those stages must
use exact catalogue/enrollment mappings, reviewed missing historical facts and
private learner access. MIG-003/MIG-004 remain In Progress; Content/media, actual
financial reconciliation, sanitized rehearsals and cutover are also outstanding.

## Verification

Pure tests cover explicit policy/version separation, lossless values and NULLs,
duplicate/parent/allowlist/date/size rejection, exact source proof and retention.
Real compiled archive/export/verify and catalogue import/replay tests run against
isolated PostgreSQL with database-enforced read-only source access. They cover
old-version behavior, populated pending fields, proof rejection, atomic rollback,
competing import processes, no native-history fabrication, no private output and
preservation of later operational changes. Pinned V1 SQL is tested separately
through `KYBERN_V1_TEST_MIGRATIONS_DIR`.

This increment has no new HTTP surface, so its live verification is the actual
operator CLI plus persisted database graphs, not a browser/unit-test simulation.
It creates no records in the main local database and makes no V1 edits.
