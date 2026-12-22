# Source-bound historical assignment media copy

MIG-005 begins with actual object copying and physical byte verification, not a
claim that retaining file keys migrated media. This increment covers historical
assignment documents only. It creates no DB rows, native file bindings, uploads,
public URLs or learner download authority. The existing learner API keeps
`filesStatus=not_migrated`. Other media families and live AWS acceptance remain
pending. MIG-003/MIG-004/MIG-005 remain In Progress.

## Two independent boundaries

1. Reviewed staging: verify source membership and physical bytes; copy into a
   dedicated private prefix; verify the destination's actual bytes and provenance.
2. Learner publication (pending): reverify the staged object and bind it to the
   exact historical submission/file under normal private-read authorization.

S3 and PostgreSQL cannot be one transaction. This stage is DB-read-only and never
holds a DB transaction while reading/writing S3. One pool is reused for the run.
Full immutable reference coverage is checked at the start/end; short fresh
authorization checks occur before each object and again before an upload.
Revocation/expiry can prevent completion after private objects were staged. No
automatic cleanup/deletion is attempted and failed-copy reports set
`partial_staging_possible=true`. Do not interpret zero aggregate counts on a
blocked report as proof no external object exists.

## CLI and explicit configuration

```text
import-v1 validate-assignment-media-copy REVIEW.json SIGNATURE.base64
import-v1 copy-assignment-media REVIEW.json SIGNATURE.base64
import-v1 verify-assignment-media-copy REVIEW.json SIGNATURE.base64
```

Use the existing trusted `KYBERN_IMPORT_REVIEW_KEY` and
`KYBERN_IMPORT_DATABASE_URL`. The DB must be an isolated clean schema-57 rehearsal
target containing completed immutable assignment-history imports. The commands
also work with a PostgreSQL-enforced read-only connection. No source-DB or
main-local migration/import is performed.

Opt in separately from live Gateway media configuration:

```text
KYBERN_IMPORT_MEDIA_ENABLED=true
KYBERN_IMPORT_MEDIA_SOURCE_BUCKET=<reviewed source bucket>
KYBERN_IMPORT_MEDIA_SOURCE_PREFIX=<reviewed source folder/>
KYBERN_IMPORT_MEDIA_TARGET_BUCKET=<different private target bucket>
KYBERN_IMPORT_MEDIA_TARGET_PREFIX=legacy-imports/<optional reviewed folder/>
AWS_REGION=<target region>
KYBERN_IMPORT_MEDIA_SOURCE_REGION=<source region, if different>
```

Credentials use the AWS SDK standard chain, preferably a dedicated migration
role. The role must have source GET/HEAD only for the reviewed prefix and target
GET/HEAD/conditional PUT for the staging prefix. This code does not create buckets,
change IAM/bucket policies, set public ACLs, or expand the Gateway task role.
Target objects request AES256 server-side encryption and conditional create-only
PUT. Migration reads require matching encryption/provenance metadata. Only
NotFound/NoSuchKey is absence; access denials fail closed rather than triggering a
fallback upload. Validate the deployed role, private bucket controls and provider
behavior with an approved test bucket before any real run.

`KYBERN_IMPORT_MEDIA_ENDPOINT` optionally selects a trusted S3-compatible endpoint,
not an input URL. HTTPS is required except localhost/127.0.0.1 HTTP when
`KYBERN_IMPORT_MEDIA_ENVIRONMENT=development`. Userinfo, query, fragment and
non-root endpoint paths are rejected. Production AWS runs should normally omit
this endpoint. Source keys never choose network hosts.

## Signed manifest

The JSON uses common Config fields with `scope: academy_assignment_media_copy`,
zero/omitted `batch_size`, and these fields:

- `version: 1` is source validation only. Explicit `version: 2` permits copy or
  destination verification; a v1 signature never becomes write authority.
- `target_schema_version: 57`, current `reviewed_at`, bounded expiry, and a new
  run ID distinct from `parent_run_id`.
- `parent_run_id`: completed `academy_assignment_history_import` run.
- `result_source_ids`: explicit selected original submission UUIDs. This permits
  bounded batches without silently omitting references inside a selected result.
- `source_sha256`: the original assignment snapshot digest, matched to the
  immutable parent rows. This is distinct from each file's physical SHA-256.
- `source_rows`: exact file-reference count, **not** parent submission count.
- `source_bucket`, `source_prefix`, `target_bucket`, `target_prefix`: exact match
  to the separately supplied runtime boundary; source and target buckets differ.
- `files`: exactly one decision for every original key/position of every selected
  result, including holds. No arbitrary additional key or URL can substitute.

Each file decision has `result_source_id`, one-based `position`, exact
`source_key`, `evidence_ref`, and `disposition` (`copy` or `hold`). A copy also
requires exact quoted `source_etag`, optional `source_version_id`, observed
`source_content_type`, reviewed `filename`/destination `content_type`,
`size_bytes` and lowercase hex `sha256` of the actual source bytes.

Do not guess missing values or claim filename labels are historical authorship.
The reviewed destination filename is a safe download label, not proof that V1
retained the original name. Source content type is checked exactly; an explicitly
reviewed type normalization (for example octet-stream to detected PDF) does not
alter bytes. An approved read-only inventory must establish these values before
signing. This increment validates/copies a supplied manifest; it does not invent
or automatically sign one.

A hold contains no copy metadata, only its original reference, evidence reference
and a recognized reason (identity/routing unresolved, missing evidence, invalid
source/media, not historical, locked recording, ambiguous relationship). Holds
are counted, never silently discarded or fetched. All-held manifests validate
but cannot execute copy. Empty/no-file scopes do not claim verified media.

Review bounds: 2 MiB, at most 1,000 selected results/1,000 references, at most 100
original keys per result, 50 MiB per copied file and 1 GiB copied bytes per run.
Files are processed sequentially with bounded reads, not unbounded goroutines or
parallel 50-MiB buffers. Overall deadline is five minutes; DB statements have a
10-second bound. Larger inventories must be partitioned into explicitly reviewed
result selections, not silently truncated. A selected oversized/unresolved result
needs separate review rather than partial position coverage.

## Membership, source and target verification

Current actor permissions: `identity.legacy_import.apply`,
`academy.legacy_learning.apply`, `academy.assignment.manage`. The existing
current-account checks apply. Selected result rows must belong to the named
completed parent run, have the reviewed original source digest/cutover, and match
every recorded key and position. Original PostgreSQL text-array references are
decoded as arrays, not split on commas. No relationship is certified merely
because an operator supplied an S3 key.

Source access exposes GET only. Requests use If-Match and the reviewed version
when supplied; returned ETag/version, length and declared source type must match.
Actual bytes are bounded, hashed and checked with Academy's existing document
format policy: PDF, PNG, JPEG, WebP, UTF-8 text, ZIP or DOCX with matching filename.
This is not malware scanning. External recording URLs and arbitrary web resources
are never fetched by this command.

Destination keys are deterministic:

```text
<target_prefix><run_id>/<result_source_id>/<position>
```

Each object carries reviewed filename/hash plus migration run/immutable-intent
markers. A fresh PUT requires If-None-Match: * and AES256 encryption. Readback
checks filename/type/length, run/intent markers and encryption, then hashes the
actual destination stream; matching metadata or ETags alone is insufficient.
Existing mismatched objects are rejected, never overwritten or adopted. A retry
can reuse only an exact provenance-and-byte match, including after a lost PUT
response. A new signature may renew expiry without changing immutable intent;
changed decisions require a new run/namespace, not replacement of staged bytes.

`validate` reads physical source objects but writes no S3/DB data. `copy` validates
source bytes, stages or verifies matching existing targets and reads back bytes.
`verify` is target-read-only and does **not** claim to reread source bytes;
`source_verified` stays zero. All modes recheck DB membership/authority.

Stdout contains only aggregate references/holds, source/target verification,
copied/reused counts and byte totals. `selected_objects_verified` describes only
the selected, unheld manifest; `learner_delivery_enabled` and
`full_migration_complete` stay false. No URLs, keys, filenames, credentials,
submission identities or review documents are logged.

## Evidence and next boundary

Compiled CLI tests compose genuine Identity/catalogue/payment/graduation/session/
assignment imports in real PostgreSQL, then use the real AWS S3 SDK against an
isolated HTTP storage fixture. Every media command uses a DB-enforced read-only
connection. They cover source ETag/version/type/hash drift, wrong membership,
holds, create-only encrypted PUT, lost-response retry, physical corruption,
provenance/encryption mismatch, expiry renewal and current authority revocation.
The fixture asserts zero source writes and no overwrites; credentials/config
discovery are isolated to synthetic values and the local endpoint. Generic and
actual pinned V1 SQL schemas are exercised. This is not a claim of live AWS or
production-data acceptance.

Next: independently reverify and attach these staged documents to historical
submissions, expose authorized private downloads, cover remaining media families,
then complete full-source rehearsals. V1 remains unchanged and may run beside V2;
no automatic cutover, bidirectional sync or duplicate billing ownership is enabled.
