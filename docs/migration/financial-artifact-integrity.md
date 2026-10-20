# Verify original financial evidence bytes

```sh
go run ./cmd/import-v1 verify-financial-artifacts \
  PAYMENT_REVIEW.json PAYMENT_SIGNATURE.base64 EVIDENCE.json ARTIFACT_DIR
```

This read-only operator command consumes an already signed version-4 payment
review and its exact normalized evidence document. It repeats source snapshot,
payment/reference/fee validation and current reviewer authorization, then hashes
the original local files referenced by the signed payment and fee digests. It
repeats source and authorization validation before returning success.

Use the existing `KYBERN_V1_DATABASE_URL`, `KYBERN_IMPORT_DATABASE_URL` and
trusted `KYBERN_IMPORT_REVIEW_KEY`. Source and target use read-only transactions;
the command creates no records, mappings, journal entries or files. It does not
fetch exports or contact a provider.

## Private bundle

Create a private directory with mode `0700`. Copy each reviewed original into
it unchanged, with mode `0600`, naming it by the lowercase SHA-256 of its exact
bytes, with no extension. Each selected row's `evidence_sha256` and
`fee_evidence_sha256` name the files to inspect. If an export contains both
payment and fee records, both fields may name the same file; that file is
hashed once. Unreferenced files in the directory are not opened.

Files must be nonempty regular files. File and directory symlinks are rejected.
Reads are confined to the opened private directory, streamed through bounded
hashing, and limited to 64 MiB per original and 256 MiB in total across distinct
selected originals. The overall command has a 60-second context, including its
database validations. Missing, altered, replaced, oversized or permissively
readable originals fail with a fixed redacted error. Older evidence versions
and reviews with no selected evidence rows cannot claim this verification.

Keep the bundle stable during verification and retain it in the restricted
evidence store alongside the signed review. The report describes bytes read
during this invocation; it does not make the filesystem immutable afterward.

## Report

Success status is `financial_artifact_bytes_verified_read_only` with
`artifact_integrity_verified: true`. `artifacts_expected`, `artifacts_verified`
and `artifact_bytes_verified` are aggregate counts of distinct files and bytes.
Existing source/payment/fee binding counts remain available. No filenames,
artifact hashes, paths, original content, payer data or record locators are
included in output or operational errors.

Artifact integrity means the available original bytes match the signed review.
The command does not parse opaque record locators or independently establish
that an export came from Paystack, that a manual approval is authentic, or that
a finance decision is correct. Those checks remain the authorized finance
reviewer's responsibility before signing. `external_authenticity_verified`,
`target_compared`, `financially_reconciled`, `target_written` and
`full_migration_complete` remain false. Held or excluded payment populations are
not silently included by this selected-artifact check. Failures exit nonzero;
the report never authorizes an import or cutover.
