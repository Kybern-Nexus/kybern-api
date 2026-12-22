# Historical assignment file binding

This stage turns verified private staging objects into immutable references on the
exact original assignment results. It does not rewrite live assignments, copy
objects again, grant new access, or authorize cutover.

```text
import-v1 validate-assignment-media-binding BINDING.json BINDING.sig MEDIA.json MEDIA.sig
import-v1 bind-assignment-media BINDING.json BINDING.sig MEDIA.json MEDIA.sig
import-v1 reconcile-assignment-media-binding BINDING.json BINDING.sig MEDIA.json MEDIA.sig
```

Use the [media copy configuration](assignment-media-copy.md), an isolated clean
schema-58 target, and the independently trusted review key. Validation and
reconciliation are read-only. The original signed v2 copy manifest is proof only:
schema-57 or expired copy approvals can still prove the original intent but
cannot authorize a new copy or binding. Binding requires fresh signed v2 approval;
v1 binding approval validates only.

The binding review uses the common Config fields with scope
`academy_assignment_media_binding`, a new run ID, zero batch size, and the same
namespace, source/target database names, cutoff, source digest and reference count
as the staging proof. Set `target_schema_version: 58`, a fresh `reviewed_at` after
the staging review, and `staging_intent_sha256` to the stored
`migration-intent-sha256` on the staged objects. The CLI independently derives
that digest from the signed staging manifest and checks it against every object.
Never copy private manifest contents or storage keys into the project tracker.

The operator must hold current Identity import, Academy historical-learning
import and assignment management authority. The command verifies the original
completed assignment run, every selected original file position, and destination
provenance, encryption, format, length and actual SHA-256. It holds no DB
transaction during storage reads. It then rechecks authority and membership
under transaction locks and atomically saves bindings, mappings and journal.
Held files aren't linked. Replay and reconciliation verify both bytes and the
committed binding; mismatches fail without replacement. Empty migration rollback
is supported, but populated rollback refuses to erase historical bindings.

The assignment-history endpoint returns only committed, owner-scoped file
metadata and Gateway download paths. `none` means no source files;
`not_migrated` means no bindings; `partially_migrated` means some but not all
source positions are bound; `verified` means every position has a binding.
These labels describe binding coverage, not current storage availability.

Downloads require a regular session and the exact active/completed, unlocked
owner enrollment. The API checks access before storage and rechecks it before
returning bytes. It buffers and verifies a maximum of 50 MiB per file, with at
most two buffered downloads in flight per Gateway instance. Missing, corrupt,
misconfigured or overloaded storage fails closed. Responses are private no-store
attachments without provider URLs or object keys. The Gateway role needs read-only
access to the approved `legacy-imports/` target prefix in its configured media
bucket; this PR does not change deployed IAM or storage policies.

Remaining: approved real-AWS role/bucket acceptance, other media families, and
the full frozen-source rehearsal. V1 remains unchanged and no production objects
are copied or published by the test suite.
