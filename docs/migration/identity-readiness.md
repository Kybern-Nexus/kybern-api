# Read-only Identity migration readiness audit

`audit-identity-readiness` answers a narrower question than "can everyone use
V2?": for the reviewed, completed principal import, what account-state actions
remain **now**? The import preview describes historical intent. This audit reads
the target after verification, password setup/reset, credential revocation,
suspension and other operational changes. It never restores historical state.

## Operator workflow

1. Complete the signed version-2 `apply-identity` run in an isolated rehearsal
   database. An incomplete/missing run is blocked rather than partially audited.
2. Retain its exact reviewed configuration and detached Ed25519 signature. If
   approval has expired, obtain a separately signed expiry renewal for the same
   run intent. Do not change actor, run ID, source snapshot, namespace or batch
   size. A different run ID must itself have completed before it can be audited.
3. Supply the trusted review key separately. Use read-only connections to the
   pinned V1 snapshot and the migrated V2 rehearsal target:

   ```sh
   go run ./cmd/import-v1 audit-identity-readiness review.json review.sig
   ```

   The existing `KYBERN_V1_DATABASE_URL`, `KYBERN_IMPORT_DATABASE_URL` and
   `KYBERN_IMPORT_REVIEW_KEY` environment variables apply. Prefer database-level
   read-only credentials in addition to the command's transaction protections.
4. Retain the aggregate JSON as restricted, point-in-time migration evidence.
   Follow up through normal Identity workflows and repeat the audit afterward.
   Successful command exit means the audit completed, not that all users are
   ready or that cutover is approved.

The actor needs the existing `identity.legacy_import.apply` permission and must
pass the existing Identity authorization checks. No new permissions are granted.
Version-1 review-only approvals are rejected. Targets must satisfy the normal
name, clean schema version 39 and source/target separation guards; the ordinary
local `kybern_v2` database is not an import/audit target.

## Report interpretation

Successful JSON has `status: "audit_completed"` and an `observation` containing
`observed_at`, total `principals`, and these **disjoint** buckets. Their sum equals
the number of reviewed canonical principals; aliases are not extra people.

| Bucket | Meaning and precedence |
| --- | --- |
| `suspended` | Account is suspended, regardless of credential/verification state. Do not activate automatically. |
| `deactivated` | Account is deactivated. Historical import must not reactivate it. |
| `verification_required` | Pending or active account has no verified email timestamp. Follow the normal verification/invitation eligibility rules. |
| `password_setup_required` | Active, verified account has no active password credential; revoked credentials do not count as active. |
| `password_change_required` | Active, verified account has an active password with the mandatory-change flag. |
| `credential_present` | Active, verified account has an active password without that flag. This is metadata, not a successful authentication test. |
| `manual_review_required` | Unsupported account-state combination, such as pending with a verified timestamp. Investigate without modifying records to satisfy the audit. |

All four flags remain false: `full_migration_complete`, `delivery_verified`,
`authentication_verified`, and `authorization_verified`. In particular, a zero
action count does not prove password knowledge/hash usability, email inbox
delivery, role permissions, employment, CMP access, Academy enrollment, billing
or readiness of frontend pages. The authorization flag concerns the migrated
subjects, not the authorization check performed on the operator.

## Integrity, consistency and privacy

The source uses the same pinned schema, complete bounded identity extraction,
checksum and signed canonical/alias/credential review as principal import. That
validation reads V1 identity records (including selected legacy hashes) but never
old session/recovery secrets. The command runs no password KDF. Target readiness
classification queries account state and credential metadata; existing original
import receipt checks still validate referenced users/credentials and provenance.
No individual IDs, addresses, hashes, evidence references or tokens appear in
the aggregate report.

The target runs in one repeatable-read, read-only transaction. The journal's new
read-only `Inspect` operation verifies the exact original intent without an
insert or `FOR UPDATE`. Completion/checkpoint counts, every original import
receipt, every user/credential mapping and final mapping counts must agree.
Missing/stale mappings, missing provenance, source drift, changed approval intent,
expired approval, revoked actor permission, or a dirty/wrong target fail closed.
Failed audits have `status: "blocked"` and no partial `observation`.

This is a snapshot, not a lock on live Identity operations. Changes committed
after its snapshot require another audit. Operator permission is checked within
that same snapshot, and approval expiry is rechecked before finishing. The
command creates no journal header/checkpoint/completion, session, recovery token,
role, outbox event or notification, and changes neither source nor target. No new
schema migration or HTTP/OpenAPI endpoint is needed.

## Verification and remaining work

The executable integration test uses actual signed files and separate trusted
public keys, enforcing read-only connections on both databases. It compares
before/after target fingerprints, observes all seven states, follows fresh
verification/setup/reset and credential revocation, replays the import, and
rejects missing/incomplete runs, changed intent, lost authority and provenance
drift. Run it with:

```sh
TEST_DATABASE_URL='postgres://kybern:kybern_local@localhost:5435/kybern_v2?sslmode=disable' \
  go test -race -count=1 -run '^TestIdentityReadinessCommandAgainstPostgreSQL$' -v ./internal/orchestration/v1import
```

Set `KYBERN_V1_TEST_MIGRATIONS_DIR` to the unchanged pinned V1 migration directory
to build source fixtures from all 32 real SQL migrations instead of CI's column
inventory fixture. The test still uses synthetic records and temporary databases;
it does not alter V1 or import a production snapshot.

[Real email/frontend verification](identity-email-delivery.md), reviewed Workforce
roster import, the remaining Academy/Billing/Content/archive/media adapters and
cross-domain reconciliation remain separate work. MIG-003 stays In Progress.
