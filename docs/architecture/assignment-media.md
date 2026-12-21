# Private assignment documents

The OPS-006 application boundary now provides private assignment uploads and
reads through the Gateway. Academy owns eligibility and submission membership;
Platform's S3 adapter owns immutable encrypted object bytes. No new database
migration is needed: revision/file metadata continues to use migration 18.

## Contract and access

- `POST /v1/academy/assignments/{assignmentID}/files`: exactly one multipart
  `file`, with Gateway session, trusted Origin and CSRF. Only an active unlocked
  enrollment can upload to an open assignment allowing files. Passed work and
  exhausted revision allowances reject uploads. The server generates the key,
  detects supported content, computes SHA-256, and returns a write-only receipt.
- `POST .../submissions`: checks actual S3 existence and exact filename, media
  type, size and SHA-256 metadata. References must belong to the learner and
  this assignment. Duplicate objects and excessive file counts are rejected.
  Upload alone does not submit work or create a revision.
- `GET /v1/academy/assignment-submissions/{submissionID}/files/{fileID}`:
  resolves the file within that submission, including previous revisions.
  Owners need eligible active/completed enrollment; instructor management needs
  the existing capability and exact-course assignment. Existing course-admin
  authority remains in the API policy; it adds no assessment UI to admin.
- Reads reauthorize on every request and stream private bytes with `no-store`,
  `nosniff`, attachment disposition, and a restrictive document CSP. Storage
  keys and S3 credentials/URLs never appear in submission responses or events.
  The browser fetches bytes with its Gateway cookie and creates a temporary blob
  preview; it revokes that URL on close. No external document viewer receives
  learner work.

## Formats and limits

Maximum 50 MiB per file and the assignment's configured file count (at most ten).
Accepted content: PDF, PNG, JPEG, WebP, UTF-8 txt/md/csv/log, DOCX and ZIP.
Filename extension must match detected structure. HTML/SVG/executables are not
accepted as document formats. Text is shown as escaped text, not executed HTML.
PDFs use a sandboxed browser viewer, images use image elements, and text previews
are limited to 64 KiB. DOCX/ZIP offer download rather than third-party conversion.
The supported formats are not a malware-scanning guarantee; recipient machines
must treat downloaded archives/documents as untrusted.

Uploads are sequential per form, support cancellation/removal and explicit
retry, and block submission until all selected files have successful receipts.
Receipt and preview state stay in the mounted form, not browser storage.
Mutating the selected list creates a new submission revision; prior revisions
and grades stay immutable. Removing a selected file does not delete historical
submitted work or an S3 object.

## Configuration and deployment boundary

Opt in with `MEDIA_S3_ENABLED=true`, `MEDIA_S3_BUCKET`, and `AWS_REGION`.
Credentials use the standard AWS SDK chain, preferably the Gateway task role.
`MEDIA_S3_ENDPOINT` optionally supports a private S3-compatible endpoint; HTTP
is limited to localhost in development. Disabled storage rejects file operations
with 503; repository-only submissions still work. No fallback public storage.

The Gateway requires `s3:PutObject` and `s3:GetObject` (including HEAD) scoped to
`assignments/*`. Put uses `If-None-Match: *`, a verified SHA-256 checksum and
AES256 server-side encryption. Reads condition the GET on the verified object
ETag so a concurrent object replacement cannot silently change the document. There is no browser PUT URL, public ACL, bucket
creation or public-policy mutation. Use S3 Block Public Access and prevent other
writers from overwriting assignment objects. This increment does not provision
AWS IAM/bucket policies or change the production bucket.

Orphaned uploads can exist when a form is abandoned, cancelled after storage, or
submission fails. Do not apply a blanket age-based expiry to `assignments/*`:
submitted revision objects must remain available. A future cleanup job must
compare old object keys to all immutable assignment-file references, apply a
retention grace period, and dry-run before deleting. Quotas, malware scanning,
and deployment lifecycle/recovery verification remain OPS-006 work.

## V1 to V2

No bulk copy, import, deletion or production object writes are performed here.
The subsequent [MIG-005 assignment copy stage](../migration/assignment-media-copy.md)
can now verify and stage source-bound historical document bytes through a
separately authorized operator CLI. It does not create native file bindings,
upload receipts or learner download routes; historical files remain
`not_migrated` until that separate publication boundary is implemented.
Existing migration manifests must preserve source keys and validate bytes,
checksum and content type before binding any imported file metadata. Imported
objects need matching S3 metadata (encoded filename and sha256) in the target
private bucket, or a separately reviewed legacy read adapter; this implementation
fails closed on missing/mismatched metadata. Do not fabricate upload receipts to
make a V1 document appear available. The canonical V1 apply target is 50 after the account profile migration.

## Evidence

Acceptance uses isolated PostgreSQL databases and the real AWS S3 SDK against a
synthetic local HTTP server. It covers learner uploads, CSRF, unsupported
content, forged metadata, wrong assignment scope, private learner/instructor
reads and grading; service checks cover prior revisions and unauthorized reads.
No production test document is uploaded by the automated suite.
