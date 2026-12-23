# Representative V1 rehearsal: offline export intake

Use an existing, authorized V1 backup in a restricted offline environment.
Do not query live V1, read its storage buckets, download referenced URLs, or
bring a raw production dump into the V2 workspace. The fixture exercise is not
evidence of representative row counts, actual media availability, or real
financial reconciliation.

## What the data owner should hand off

1. An approved **sanitized** PostgreSQL custom-format dump, with SHA-256,
   export/cutoff time in UTC, the source backup's non-sensitive provenance,
   reviewer approval, schema version and migration revision. The importer
   recognizes clean V1 schema 32 (the original
   [inventory](v1-schema-manifest.json)) and a separate schema 34 pin for
   rehearsal-named databases. Schema 34 uses V1 API revision
   `402c4c6a111a1cf6acbf187213facf43f585edbd` and migration tree
   `095dbe4a31433d9e64513cb9713b610db76423c1`. The importer checks the
   complete column inventory and the types changed or added by migrations
   33–34. Signed reviews must match the inspected revision and migration tree,
   even if the row content digest happens to be identical between revisions.
   Report mismatches; never rewrite migration bookkeeping to pass validation.
2. A redacted scope and control-total report: table counts, deliberate
   exclusions and reason counts, relationship checks, and independently
   reviewed financial controls in minor units, where approved for sharing.
   Preserve joins, cohort/course relationships, ownership, record ordering,
   assignment file positions, repeated references, and statuses. Preserve
   payment relationships and consistency needed for reconciliation, but
   replace real payer data and provider references consistently. Simulated
   evidence cannot attest real settlements.
3. An aggregate media catalog and a restricted position-level ledger keyed by
   stable sanitized references. Record the family, parent record alias,
   original ordinal, object/link class, visibility, and proposed review
   disposition. Include missing, duplicate, inaccessible and ambiguous
   references. Keep any original-key crosswalk in the data owner's restricted
   environment. If a pre-existing offline media catalog or safe media export
   is unavailable, mark physical verification pending rather than guessing.

The source owner should replace or remove real names, contact details,
credentials, tokens, sensitive metadata, private URLs and free text (including
assignment feedback, transcripts and uploaded content). No live credential or
routable learner address should survive. Reinspect the sanitized export
independently before transferring it. Keep dump files, media and restricted
ledgers out of Git and chat.

For schema 34, preserve capstone comment presence (NULL, blank or non-empty)
while replacing non-empty text, and retain the source update timestamp only
where approved. Both fields are covered by the capstone inspection digest and
remain in the restricted sanitized export. They are not imported into the
operational capstone or public alumni projection. A last-update timestamp is
not evidence of a historical review or publication time.

Store the approved bundle and any encrypted source backup in durable,
access-controlled storage with reviewed retention. A temporary directory is
only processing space; do not keep the sole backup or decryption key there.

## Review once the bundle is approved

Source inspections identify `graduated` as a historical completion review
queue, `SYSTEM_SCHOLARSHIP` as a scholarship accounting review queue, and
`Partial` as a separate historical application review queue. These labels
do not authorize enrollment completion, alumni publication, settlement
recognition, or application conversion. In particular, observed ledger
totals can include scholarship credits and are not provider cash totals.

Map historical graduates offline to exactly one learner, cohort and reviewed
approved capstone. Do not treat the source status, capstone last-update time,
or alumni creation time as verified reviewer attribution or approval time.
The signed capstone import can complete a previously reconciled enrollment
while the alumni row is explicitly held with `publication_withheld`.
If the enrollment, Finance evidence, or historical capstone approval is
unresolved, keep the mapping as evidence only; do not seed an active
enrollment or write a graduation around those checks.

- Verify the artifact digest and provenance before restoring it into a fresh,
  isolated PostgreSQL database. Compare schema, counts, relationships and
  control totals with the approved manifest. Run inspections with a read-only
  source connection. Never use a shared V2 target.
- Count **references** separately from distinct objects. Do not drop
  duplicates or missing positions. Run the
  [aggregate reference inventory](rehearsal-media-inventory.sql) on the restored
  copy for schema 32. For schema 34, use the reviewed offline reference ledger
  and its aggregate counts; the schema-32 script intentionally rejects it.
  Neither method establishes object existence, ownership, permissions or bytes.
- Treat assignment attachments as private. A copy candidate must match its
  exact source submission and file position, and have reviewed source
  boundary, version or ETag, content type, length and physical SHA-256
  evidence as required by the
  [copy contract](assignment-media-copy.md). Use approved offline-safe files
  only. Hold missing or unsupported media and verify only the selected copied
  files are bound. Do not pass a raw original key to the rehearsal importer.
- Review class and week recordings as links with mapping and visibility
  evidence; keep locked and ambiguous references held. Keep learner avatars
  restricted. Review discussion attachments and public profile/capstone
  links separately; a URL in the export is not publication consent.
- Record reviewer decisions and remaining holds before issuing any
  representative-run approvals. Do not close MIG-005/006/007 or schedule
  cutover based on the synthetic run or on a database-only inventory.
