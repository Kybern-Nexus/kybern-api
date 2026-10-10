# MIG-003 evidence archive through PR #183

Verbatim snapshot of issue #71's body before the assignment-history review
increment, retained because the GitHub body was approaching its size limit.
Later status belongs to the live issue and subsequent evidence, not this snapshot.

---

<!-- kybern-v2-task:MIG-003 -->

## Objective

Build repeatable extract/transform/load tooling.

## Milestone goal

Prove repeatable, reconciled migration before production cutover.

## Tracking

- Task ID: `MIG-003`
- Milestone: `Milestone 6 — V1 Data Migration`
- Plan status: `IN PROGRESS`
- Depends on: `MIG-001`, `MIG-002`
- Current increment: Academy assignment source inspection (verified, published and merged)
- Commit: `cec068dfe42d432fd148b86df0d1e3299fde4094`
- Pull request: #183 (merged)
- Previous increments: #166, #167, #168, #169, #170, #171, #172, #173, #174, #175, #176, #177, #178, #179, #180, #181 and #182 (merged)

MIG-003 spans multiple reviewable increments. PR #182 binds catalogue import to exact verified restricted archive proof. Session/assignment adapters, broader migration stages and production lifecycle deployment remain pending; the parent issue/project remains In Progress.

## Acceptance criteria — implemented first increment

- [x] Add an operator CLI with inspect, signed validation, and apply modes for the independent Consulting contacts rehearsal stage.
- [x] Bind the configuration to the reviewed source revision, source count/checksum, actor, namespace, cutover time, expiry, and rehearsal target.
- [x] Validate the pinned clean V1 version and all 30 tables/243 columns before extracting contacts.
- [x] Use a PostgreSQL repeatable-read, read-only source transaction and read no credentials or recovery/session secrets.
- [x] Apply the same contact intake rules as the live Consulting API, preserving timestamp and email spelling without truncation or fabricated values.
- [x] Commit leads and legacy-ID mappings atomically; exact replay returns stable records and retains later operational changes.
- [x] Reject source/target drift, partial mapping/target state, stale mapped rows after a signed source subset, expired/untrusted configurations and unauthorized actors.
- [x] Exclude concurrent contacts imports and roll back the whole stage if any row fails.
- [x] Suppress live enquiry events/notifications for historical contacts and return privacy-safe aggregate reports.
- [x] Execute the actual compiled CLI with signed files against real PostgreSQL source/target databases, including a source materialized from the pinned V1 SQL migrations.

## Acceptance criteria — published checkpoint increment

- [x] Preserve version-1 whole-stage rollback; require a newly signed version-2 configuration with batch size 1–1000 to opt into batching.
- [x] Commit domain records, legacy-ID mappings and the batch receipt in the same PostgreSQL transaction.
- [x] Persist immutable run intent and append-only checkpoint/completion records through tracked reversible SQL migration 35.
- [x] Enforce bounded ordered progress, consistent cumulative counts and completion only after the reviewed row count is processed.
- [x] Revalidate the entire reviewed source and check checkpointed target intake/mappings before advancing the remaining batches; do not silently recreate missing records.
- [x] Bind resume to the same actor, source/target, snapshot, namespace, cutover and batch size; allow only separately signed expiry renewal within the same run intent.
- [x] Keep the advisory lock on the same dedicated database connection as all batch writes, including cleanup after backend loss and panic.
- [x] Return separate inserted/replayed/resumed/processed/batch counters and an interrupted status without claiming whole-stage rollback.
- [x] Verify real executable processes, mid-batch rollback, fresh-process resume, corruption/missing-target rejection, completed replay and operational-state preservation.
- [x] Document the operator recovery procedure and remaining cross-domain limitations.

## Acceptance criteria — published Identity review increment

- [x] Add inspect-identity and signed validate-identity operator commands; version-1 review approvals cannot authorize Identity writes.
- [x] Require every V1 users/students row to appear exactly once in explicit canonical/alias review groups; quarantine unresolved email collisions, cross-email merges and missing references.
- [x] Require explicit credential selection or password setup; validate the complete bcrypt encoding and the existing live-authentication cost bound without running a KDF during preflight.
- [x] Require reviewed address-control evidence before previewing verified/active state; otherwise preview pending verification.
- [x] Preserve selected first-login flags, default null to mandatory change with a counter, and document trustworthy creation-time and null fallback rules.
- [x] Ignore V1 role labels as authority; never infer Workforce membership or shared Identity suspension from Academy-only discipline.
- [x] Bind signed review to source schema/count/checksum, actor, namespace, cutover, expiry and isolated target; reject nested duplicate/case-duplicate/unknown keys.
- [x] Bound review JSON, nesting and source row count; report aggregate counts without emails, source IDs, hashes, tokens or evidence references.
- [x] Check reviewing actor authority and target email/ID conflicts through Identity boundaries using a read-only target transaction.
- [x] Prove read-only library and actual compiled CLI behavior against PostgreSQL, including source fixtures built from the actual pinned V1 migrations.
- [x] Publish verified code, tests and operator documentation without adding a schema or modifying V1.

## Acceptance criteria — published Identity persistence increment

- [x] Add signed version-2 apply-identity with batches of 1–1000 principals; require dedicated identity.legacy_import.apply permission and reject version-1 write approvals.
- [x] Persist reviewed canonical users, approved aliases and exactly one selected supported bcrypt credential or explicit setup-only state using Identity-owned validation and repositories.
- [x] Require reviewed address control for initial verified/active state; otherwise keep pending, without inferring authority from V1 role labels.
- [x] Add immutable original-state receipts via tracked reversible migration 36; no implicit role-permission grants.
- [x] Commit user/credential/receipt/mappings/checkpoint in one bounded transaction; a later failure rolls back its entire current batch.
- [x] Recheck source fingerprint, actor, approval and prior checkpoints; support separately signed expiry renewal and safe fresh-process resume.
- [x] Preserve live password upgrades/changes, email/status/verification and credential revocation on replay; reject changed original intent or missing provenance rather than repairing it.
- [x] Exclude competing Identity importers on the same dedicated session connection; reconcile exact user/credential mapping counts before completion.
- [x] Emit only aggregate operator output; import no roles, Workforce memberships, CMP access, old tokens or sessions, and send no onboarding messages.
- [x] Verify actual CLI processes against the unchanged pinned V1 SQL schema and real gateway HTTP login/password changes against PostgreSQL.
- [x] Publish code, tests, tracked migration, operator recovery/retention documentation and explicit remaining scope.

## Acceptance criteria — published Identity role increment

- [x] Add separately signed validate-identity-roles / apply-identity-roles commands, scoped to existing imported canonical principals.
- [x] Require dedicated identity.legacy_roles.apply plus the corresponding invitation authority; reject account-only authority and self-grants.
- [x] Allow only explicitly reviewed platform.admin / academy.instructor roles; reject student, Workforce, CMP and custom-role imports.
- [x] Bind approval to role ID/key, exact sorted permission set, evidence and grant/expiry times; do not create or modify the role catalogue.
- [x] Require active, email-verified imported subjects for initial grants and reject unrelated current assignments rather than adopting them.
- [x] Add immutable original role-import receipts through tracked reversible migration 37 with no automatic permission grants.
- [x] Commit assignments, receipts, synthetic mappings and checkpoints atomically, supporting durable fresh-process resume and separately signed expiry renewal.
- [x] Preserve revocation, current expiry and account suspension on replay; reject original-intent/catalogue drift, missing provenance and stale mapping counts.
- [x] Share the principal stage's dedicated-connection lock and stabilize catalogue/subject state within write transactions.
- [x] Prove real CLI rollback/resume and live HTTP authorization/revocation behavior against PostgreSQL, including actual pinned V1 SQL fixtures.
- [x] Document retained provenance, recovery, restricted approval evidence and remaining business boundaries.

## Acceptance criteria — published Identity email backend increment

- [x] Add a Resend adapter behind the Platform notification port and Identity orchestration bridge, covering verification, reset, first-password setup and privileged invitations.
- [x] Require explicit email opt-in and valid sender/action URL configuration; a staged API key alone does not enable sending.
- [x] Add anonymous first-password setup requests for existing active, verified users without an active password, with uniform 202 acceptance and no user/role/enrollment creation.
- [x] Attempt failed setup-token revocation using a separate bounded cleanup context and record privacy-safe security telemetry.
- [x] Use a fixed HTTPS provider endpoint, allowlisted templates, fragment action URLs, stable action idempotency keys, redirect/automatic-replay refusal, bounded timeouts/concurrency/responses and sanitized diagnostics.
- [x] Preserve HTTP transport ownership of request buffers and cover delayed transport consumption with a regression test.
- [x] Verify real network HTTP and PostgreSQL verification/setup/login/reset/import-replay journeys using a synthetic Resend HTTP provider.
- [x] Update OpenAPI and document the four future frontend pages, exact payloads, safe token handling and rollout boundaries.
- [x] Commit and publish the locally verified backend implementation without schema changes or V1 modifications.
- [ ] Verify a real Resend sender, approved recipient/inbox and future frontend action completion.
- [ ] Implement/review distributed recovery email abuse controls and sending-quota monitoring before public enablement.
- [ ] Complete any reviewed bulk imported-account dispatch/resume workflow; imports remain silent in this increment.

## Acceptance criteria — published Identity readiness increment

- [x] Add audit-identity-readiness for a signed, completed version-2 principal import; reject missing/incomplete runs and version-1 approvals.
- [x] Revalidate pinned source schema/count/checksum, operator authority and approval expiry, exact journal intent/completion, original receipts and mapping counts.
- [x] Report disjoint current-state counts for suspended, deactivated, unverified, first-password, mandatory-change, credential-present and manual-review accounts.
- [x] Classify through Identity-owned metadata inspection and inspect the journal without creating headers/checkpoints or taking write locks.
- [x] Use a repeatable-read, read-only target snapshot; publish no partial observation after an integrity failure.
- [x] Keep full-migration, delivery, authentication and subject-authorization verification flags false; print no individual account IDs, emails, hashes, tokens or evidence references.
- [x] Verify actual compiled CLI processes using signed files, a separate trusted key, read-only source/target connections and real PostgreSQL.
- [x] Verify current-state changes after verification/setup/reset, credential revocation and import replay, with no-write fingerprints and failure guards.
- [x] Document operator interpretation, expiry renewal, snapshot limitations and remaining scope without HTTP or schema changes.
- [x] Commit, publish and merge verified V2-only code and documentation.

## Remaining acceptance criteria — required before MIG-003 is Done

- [x] Implement read-only signed principal/credential review preflight for V1 users and students, with explicit collision, credential and address-control decisions.
- [x] Implement reviewed Identity user/credential persistence and approved aliases with safe replay after credential upgrades/password changes; obsolete secrets remain excluded.
- [x] Implement explicitly reviewed administrator/instructor role assignments with revocation-safe replay; never infer privilege/employment from V1 labels.
- [ ] Implement enrollment-derived student role assignments with the enrollment adapters.
- [ ] Implement verification/password-setup delivery for imported accounts.
- [ ] Implement the reviewed Workforce roster import and related authorization boundaries.
- [ ] Implement cohort/course/instructor/curriculum and canonical application/reservation/enrollment transformations.
- [ ] Implement Billing imports with required financial evidence and blocking reconciliation, coordinated with MIG-004.
- [ ] Implement Academy historical learning, attendance, submissions, discussions, discipline, graduation/alumni, and notification adapters.
- [ ] Implement Content adapters with reviewed owners and MDX registry input.
- [ ] Implement restricted archives, media references/manifests, and complete explicit mapping dispositions across all V1 fields.
- [x] Implement bounded batch checkpoints and restart-safe resume for the scoped contacts adapter, with durable run intent and atomic receipts.
- [ ] Implement dependency-ordered cross-domain stage resume and per-entity reconciliation output across the remaining adapters.
- [ ] Prove the full ETL workflow with representative cross-domain source data and publish all remaining verified implementation.

## Definition of done

- [ ] All required production ETL adapters and orchestration are implemented (contacts/checkpoints, reviewed Identity users/credentials and approved administrator/instructor roles are implemented; student roles, setup delivery and other adapters remain).
- [ ] Full cross-domain unit and integration coverage passes (published scoped increments and existing repository checks pass).
- [x] Formatting, vetting, OpenAPI validation, all current tests, and command builds pass for the published increment.
- [x] Database changes use reversible tracked migrations (migrations 34–35 track legacy mappings and journal storage; migration 36 tracks original Identity receipts and migration 37 tracks role-import receipts; both new import permissions are ungranted).
- [x] API changes update the OpenAPI contract (no HTTP API changed in this increment).
- [x] First-increment operational logs and counters are privacy-safe; broader ETL observability remains in the remaining acceptance criteria.
- [x] Architecture/migration documentation identifies ownership, rehearsal scope, operator procedure, and limitations.
- [x] No unrelated repository is modified; V1 remains unchanged.
- [x] The verified scoped increments are committed and published to GitHub for review; the overall task is not complete.

## Verification evidence — first increment

- Added `cmd/import-v1` and the scoped `internal/orchestration/v1import` coordinator. The binary explicitly rejects unsupported scopes/production target names and always reports `full_migration_complete: false`.
- Ed25519 signature verification uses the exact file bytes and a separately trusted review key. Unknown, duplicate/case-duplicate, expired, malformed, or tampered configuration is rejected.
- Schema checks use the embedded MIG-001 manifest, not a separately maintained copy. All eight contact fields have a concrete transformation.
- Shared Consulting construction keeps live and imported intake validation aligned. Consulting owns the import SQL; the coordinator uses Identity's authorization boundary and platform legacy-ID storage.
- A forced failure on the second lead proves that the first lead and all mappings roll back. Retry then imports both successfully.
- Exact replay preserves current contacted status and version. Changed raw source, changed target intake, source subsets leaving stale mappings, and invalid source records block the stage.
- Invalid records produce counts and the first ordinal without exposing contact values; no quarantine payload store or partial skip is claimed.
- PostgreSQL rejects an attempted source write with SQLSTATE 25006. An independent transaction holding the stage lock makes another importer return a bounded busy result.
- `make test-integration` passed for the full existing PostgreSQL/Redis suite, including current Consulting HTTP and notification workflows.
- `make check` passed.
- `KYBERN_V1_TEST_MIGRATIONS_DIR=... make test-import-v1` passed under the race detector against PostgreSQL 17 on localhost:5435. Source databases were materialized using all 32 V1 SQL migrations from commit `8bcdc5248d998eeca681d3adf424e8693ebc5c7b`, migration tree `7963bd08d15a4603fd9a97c52ca65ae7fdfd3f30`.
- The actual compiled executable consumed reviewed JSON, a temporary test signature and separate trusted key. Validate wrote zero rows; apply created one lead/one mapping; replay returned one existing row with zero duplicate records or notification events.
- Persistent local `kybern_v2` remains at version 34 with `dirty=false`; no temporary test databases remain.
- GitHub backend, migrations, and integration CI all passed on PR #166 for commit `39363258e54283b34b864ff6e954dad244bb24f7`.

## Verification evidence — checkpoint increment

- PR #167 publishes commit `e866fae7137f27e0f37e2f9fc849876906ef3f95`.
- `make check` and the complete `make test-integration` PostgreSQL/Redis race-detector suite passed on the final local code.
- The scoped CLI suite passed with source fixtures materialized from all 32 pinned V1 SQL migrations; V1 remains unchanged.
- Five-row live database test: rows one and two committed, failure on row four rolled back row three and that batch's mapping/receipt, then resume imported the final three rows including a short last batch.
- The compiled CLI ran in separate processes with actual signed files: a committed first-row replay survived a later-batch error; a new process resumed and inserted the second lead. Database verification showed two leads, two mappings and zero notifications/outbox events.
- Privileged corruption and a missing checkpointed target were detected without silent repair. Later operational status/version remained intact.
- Journal, batch recovery and backend-loss/panic lock tests passed three repeated race-detector runs.
- Migration 35 up/down/reapply passed against real PostgreSQL. Persistent local `kybern_v2` on port 5435 is now version 35 with `dirty=false`; all three journal tables are empty. Temporary test database count returned to zero.
- GitHub backend, migrations and integration CI all passed for PR #167 at exact head `e866fae7137f27e0f37e2f9fc849876906ef3f95` (run 34320232491).

## Verification evidence — Identity review increment

- PR #168 publishes commit `ac48dda33bbb1652539d44c2c0862aab583a65b8`. This is a read-only migration review, not new approval requirements for live student enrollment.
- `make check` and the full `make test-integration` PostgreSQL/Redis race-detector suite passed.
- `KYBERN_V1_TEST_MIGRATIONS_DIR=... make test-import-v1` passed using all 32 pinned V1 SQL migrations, including the source row-limit guard.
- The compiled executable used exact signed files, a separately supplied trusted key, and read-only source/target connection settings.
- Three synthetic source rows yielded two reviewed principals, one approved alias, one selected bcrypt credential and one fresh password-setup decision. Null first-login and creation-time fallbacks were reported.
- Repeated live preflight created zero users, credentials, sessions, roles, mappings, checkpoints, Workforce memberships or outbox events. The source identity snapshot remained identical.
- Tests reject unreviewed collisions, unsupported selected hashes, invalid evidence times, missing source rows, changed source credentials, existing target accounts, unauthorized/suspended reviewers, tampered files and Identity write commands.
- Output privacy checks reject leaked emails, source IDs, hashes, old recovery/verification tokens and evidence references. Selected source-account diagnostic formatting is redacted.
- Legacy credential validation covers bcrypt versions, length, canonical salt/checksum encoding and work-factor bounds without KDF execution.
- No new migration was needed. Persistent local PostgreSQL remains at version 35, `dirty=false`; no temporary test databases remained. V1 remains unchanged at the pinned commit.
- GitHub backend, migrations and integration CI all passed for PR #168 at exact head `ac48dda33bbb1652539d44c2c0862aab583a65b8` (run 34322271176).

## Verification evidence — Identity persistence increment

- PR #169 publishes commit `05a7592ce58ae4b0da5035c61657fa2e43ada773`; this is rehearsal tooling, not production cutover or new approval rules for live student enrollment.
- `make check` passed (formatting, vet, OpenAPI validation, all current unit tests and command builds).
- The complete `make test-integration` PostgreSQL/Redis race-detector suite passed, including migration 36 up/down/up.
- `KYBERN_V1_TEST_MIGRATIONS_DIR=... make test-import-v1` passed with all 32 actual pinned V1 SQL migrations. The source connection had default_transaction_read_only enabled; source fingerprint remained identical.
- Three synthetic source accounts became two reviewed users, one approved alias, one selected bcrypt credential and one setup-only pending account: two import receipts, four mappings, zero imported role assignments/sessions/outbox events.
- A forced second-principal failure with batch size two left zero users, credentials, mappings, receipts or checkpoints. With batch size one, the first principal's complete batch survived the second-principal failure.
- A separately launched executable resumed after freshly signed expiry renewal; completed-run replay and a new run reused the original accounts without duplicates. Changed batch size within the same run, onboarding-only permission, version-1 write approval, competing importers and a suspended reviewer were rejected.
- Actual HTTP login against the test gateway upgraded imported bcrypt to Argon2id. The first-login password-change endpoint returned 204; after import replay the old password returned 401, and the new password returned 200 without restoring the mandatory-change flag.
- Later email and suspension changes survived replay; changed original intent was rejected. Receipt update and deletion of the referenced original credential were rejected by PostgreSQL.
- These are live executable and network-HTTP checks, not a claim of manual browser interaction.
- Persistent local PostgreSQL on port 5435 is migration 36, dirty=false, with zero import receipts and zero roles granted the new import permission. Temporary test database count returned to zero.
- V1 is unchanged at pinned commit `8bcdc5248d998eeca681d3adf424e8693ebc5c7b`. No production source or target was imported.
- GitHub backend, migrations and integration CI all passed on exact PR #169 head `05a7592ce58ae4b0da5035c61657fa2e43ada773` (run 34404996150). The overall issue/project remains In Progress.

## Verification evidence — Identity role increment

- PR #170 publishes commit `bf756d0020e8a987dfe8c775e863c4aca856af58`. This is rehearsal-only historical authorization, not self-registration or an employment inference.
- Final `make check` passed: formatting, vet, OpenAPI validation, unit tests and command builds.
- Full `make test-integration` passed under the race detector. The final complete integration suite also passed with `KYBERN_V1_TEST_MIGRATIONS_DIR` set to all 32 actual pinned V1 SQL migrations.
- The compiled CLI used exact signed review files, separately trusted Ed25519 keys and read-only source credentials. Validation created no role assignments.
- Two reviewed source users received two explicitly reviewed roles. A second-role failure rolled back both grants/receipts/mappings/checkpoints when in one batch; with batch size one, the earlier grant remained and a fresh process resumed the second after signed expiry renewal.
- Completed-run and new-run replay retained revocation and account suspension with no duplicate grants.
- Account-only permission, missing invitation authority, missing imported principals, unverified subjects, unrelated assignments, changed run intent, permission-set drift, stale role mappings, competing importers and revoked actor authority all blocked as expected.
- Actual gateway HTTP requests returned 403 before an administrator grant, 201 after it, 403 after revocation in the existing session, and 403 after import replay. The final forbidden invitation was never delivered.
- Role import emitted no onboarding events; isolated database checks showed zero Workforce members and zero staff application-access grants.
- Migration 37 up/down/up passed. PostgreSQL rejected receipt updates and physical deletion of an original referenced assignment.
- Persistent local PostgreSQL on port 5435 is version 37, dirty=false, with zero role-import receipts and zero grants of identity.legacy_roles.apply. Temporary test database count returned to zero.
- V1 remained unchanged at pinned commit `8bcdc5248d998eeca681d3adf424e8693ebc5c7b`. No production data or real role assignments were imported.
- GitHub backend, migrations and integration CI all passed on exact PR #170 head `bf756d0020e8a987dfe8c775e863c4aca856af58` (run 34444101734). The overall issue/project remains In Progress.

## Verification evidence — Identity email backend increment

- PR #171 publishes final commit `ec76ef01e31c9e2145bffb5d649a8eb0ae9f590a`.
- Final `make check` passed: formatting, vet, OpenAPI validation, all tests and all command builds. OpenAPI compatibility found no breaking changes.
- The complete local `make test-integration` passed under the race detector against PostgreSQL 17 on localhost:5435 and Redis on localhost:6380.
- Resend transport and Identity bridge tests passed under the race detector: all four templates, exact envelopes/headers/fragment links, stable action keys, config/diagnostic redaction, cancellation, redirect refusal, response/concurrency/time bounds and retained request-buffer ownership.
- Real network gateway HTTP and a local Resend-format HTTP provider, backed by migrated PostgreSQL, verified: silent setup-only import; no setup before verification; email confirmation 200; first password 204; Argon2id login 200; token reuse 400; password reset 204; login with the new password; and import replay preserving the live credential.
- Known/ineligible/unknown setup requests and simulated provider failure returned the same 202 response. A failed setup send revoked the issued token; attempting to consume that token returned 400. Missing delivery returned 503 without issuing a setup secret.
- A separately compiled gateway on temporary port 8082 served Swagger with 200, refused setup with 503 while disabled despite a staged synthetic key, and exited 1 for incomplete enabled configuration without printing that key. The process was stopped after verification.
- Persistent local PostgreSQL remains migration 37, dirty=false. No schema migration was needed and the final temporary test database count was zero. V1 was not modified.
- GitHub backend, migrations and integration CI all passed for exact head `ec76ef01e31c9e2145bffb5d649a8eb0ae9f590a` (run 34471149417).
- No real Resend email was sent, and no future frontend was claimed verified. Sender/inbox/frontend verification, distributed email abuse controls and any reviewed bulk migration dispatch remain pending. The overall issue/project remains In Progress.

## Verification evidence — Identity readiness increment

- PR #172 publishes commit `a5bc56cc3c1c3134549646233896329734ecff93` and is now merged.
- Verification performed on 2026-09-10: final `make check` and the complete `make test-integration` PostgreSQL/Redis race-detector suite passed.
- The actual compiled CLI consumed exact signed files with a separate trusted Ed25519 key. Both source and target connections enforced default_transaction_read_only=on.
- Seven synthetic canonical principals covered all seven account-state buckets. Fresh verification/setup, reset and credential revocation changed the counts as expected; completed import replay preserved live state.
- Repeated successful and failed audits preserved fingerprints of the checked Identity records, secrets, sessions, role assignments, import receipts, mappings, journal tables and outbox events.
- Missing/partial runs, review-only approvals, changed run ID/batch/namespace, dirty target, removed operator permission, source drift and missing mapping were rejected without partial observations.
- A missing-mapping corruption exercise bypassed and restored immutability only in a disposable synthetic database, then proved detection; it is not an operator repair workflow.
- The real-CLI test also passed with source fixtures built from all 32 unchanged V1 SQL migrations at pinned commit `8bcdc5248d998eeca681d3adf424e8693ebc5c7b`. V1 remained unchanged.
- Read-only journal inspection covered completed/empty runs and intent mismatches; existing write/checkpoint/replay tests also passed.
- No schema or HTTP/API changes were needed. At verification, local PostgreSQL was version 37, dirty=false, with zero remaining temporary test databases.
- GitHub backend, migrations and integration CI passed on exact head `a5bc56cc3c1c3134549646233896329734ecff93` (run 34524165911).
- This is executable/database verification, not browser or inbox verification. Email enablement, real delivery, subject access and full migration readiness are not claimed. MIG-003 remains In Progress.


## Acceptance criteria — published Workforce roster preflight increment

- [x] Add an actual signed `validate-workforce-roster` CLI command with no apply mode.
- [x] Require explicit imported Identity UUIDs, employee/contractor relationships, lifecycle dates, business arms and bounded evidence references; never infer employment from old roles.
- [x] Reject invalid/ambiguous/duplicate JSON, invalid timelines, expired approval and non-rehearsal targets; bound reviews to 2 MiB/1,000 members.
- [x] Use Identity-owned provenance/activation inspection and Workforce-owned relationship conflict inspection without cross-domain SQL in orchestration.
- [x] Require three explicit actor permissions and a clean schema-37 target in a repeatable-read, read-only transaction.
- [x] Block active roster members with inactive/unverified Identity and reject adoption of existing current or historical staff relationships.
- [x] Return aggregate-only reports; create no staff, credentials, roles, invitations, journal state, tokens or outbox events.
- [x] Verify through unit checks and the actual signed CLI with real PostgreSQL and enforced read-only connections, including unchanged table fingerprints.
- [x] Pass formatting, vet, OpenAPI validation, all unit tests, builds and the full race-enabled PostgreSQL/Redis integration suite.
- [x] Document the reviewed contract, one-relationship/one-interval limits, operator permissions, exclusions and subsequent persistence boundary.
- [x] Commit and publish verified implementation as `295cb88d7abf4466355ced38f88bb601a4afee5f`, PR #173; exact-head backend, migrations and integration CI pass.
- [x] Implement the subsequent transactional Workforce roster apply/receipts/replay increment — PR #174. The original version-1 preflight remains read-only.

## Completion evidence — Workforce roster preflight (2026-09-14)

- `make check` and `make test-integration` passed on the final local patch.
- The actual compiled CLI validated signed files against PostgreSQL with `default_transaction_read_only=on` after a real Identity principal import. It covered repeatability, missing provenance, inactive account denial, suspended staff preservation, permission denial, dirty schema, target mismatch and existing relationship conflict.
- Fingerprints of Identity accounts/credentials/sessions/secrets/roles/receipts, legacy mappings/import journal, Workforce members/arms and outbox remained unchanged by every CLI attempt.
- Additional race-enabled actual CLI verification passed with the temporary source built from all pinned V1 SQL migrations at `8bcdc5248d998eeca681d3adf424e8693ebc5c7b`. V1 working tree remained clean; no V1 changes.
- Main local database remained schema 37, dirty=false, with zero temporary `kybern_test_*` databases after the final suite. PostgreSQL and Redis remain on ports 5435 and 6380.
- Exact head `295cb88d7abf4466355ced38f88bb601a4afee5f`: GitHub CI run 34816900427.
- No HTTP/schema change; verification used the real operator executable rather than a browser because this increment has no browser surface. No emails sent, no staff provisioned, no CMP access granted.
- PR #173 was reviewed and merged by the user. MIG-003 remains open / In Progress.


## Acceptance criteria — published Workforce roster import increment

- [x] Add a separate `apply-workforce-roster` command requiring explicitly signed version-2 approval; old version-1 signatures never authorize writes.
- [x] Require `workforce.legacy_import.apply` in addition to existing Identity-import/member/arm permissions; do not grant it automatically.
- [x] Add reversible tracked migration 38 for immutable original member and arm receipts, without modifying V1.
- [x] Commit the bounded roster, receipts and shared run/checkpoint/completion journal atomically; late write failures roll back the entire stage.
- [x] Exclude concurrent imports, stabilize Identity subjects, serialize competing live Workforce writes and bound lock waits.
- [x] Preserve later suspension, offboarding, new arms and Identity state on exact replay; reject changed evidence, conflicting intent, missing original links and unrelated existing records.
- [x] Keep reports aggregate-only and sanitized, with separate imported/replayed member counts and domain rows written; no messages, tokens, lifecycle events, roles or product grants.
- [x] Verify the actual signed CLI against real PostgreSQL, including rollback, concurrency, populated migration down/up, and service-driven lifecycle changes.
- [x] Pass formatting, vetting, OpenAPI validation, unit tests, command builds, migration lifecycle and the full race-enabled PostgreSQL/Redis integration suite.
- [x] Document limits, operator steps, replay semantics, schema rollback consequences, and remaining migration boundaries.
- [x] Commit/publish verified implementation as `9ce96c50761a1160be078e749bbdfc6238b547ca`, PR #174; exact-head backend, migrations and integration CI pass.
- [ ] Run an approved real Workforce roster rehearsal and remaining Academy/Billing/Content/archive/media migration stages. This implementation does not complete MIG-003.

## Completion evidence — Workforce roster import (2026-09-14)

- `make check`, `make test-migrations`, and `make test-integration` passed.
- The actual compiled CLI read signed JSON/signature files and used a real PostgreSQL target after a real Identity import. Cases covered version-1 write denial, missing write permission, inactive-account denial, late arm-write rollback, held import advisory lock and live table-lock timeout.
- First apply created two reviewed members and two arms. Same-run replay created no domain rows. A new signed run replayed existing receipts without altering staff. Changed evidence was rejected both under the original run ID and a new run ID.
- Read-only preflight used `default_transaction_read_only=on`. Fingerprints confirmed no unwanted Identity account/credential/session/token/role or outbox writes; exact replay preserved all staff/receipt/journal state.
- Actual Workforce service operations added a new arm, suspended and then offboarded an imported member. Replay preserved these changes and Identity suspension. Receipt mutation and corrupted original arm linkage were rejected.
- Migration 38 up/down/up passed, including a populated downgrade that retained staff rows; missing provenance after re-up blocked replay.
- Additional race-enabled actual CLI verification passed using all unchanged pinned V1 SQL migrations to build the temporary source. The V1 working tree remained clean.
- Local `cmd/migrate up` and `version` succeeded: version 38, dirty=false. Zero temporary test databases remained; zero roster-import receipts exist in ordinary local `kybern_v2`.
- Exact head `9ce96c50761a1160be078e749bbdfc6238b547ca`: GitHub CI run 34877205474.
- No HTTP API change. Verification is actual operator CLI/database execution rather than browser testing; no real staff roster or production cutover is claimed.
- PR #174 was reviewed and merged by the user. MIG-003 remains open / In Progress.


## Acceptance criteria — published Academy cohort inspection increment

- [x] Add the actual `inspect-academy-cohorts CUTOVER_RFC3339` operator command with explicit cutover validation.
- [x] Require the pinned clean V1 schema and read cohorts in a repeatable-read/read-only transaction; no target connection is used.
- [x] Produce deterministic cohort snapshot counts/checksum and aggregate lifecycle/input-reason counters, using Academy-owned name validation.
- [x] Keep raw cohort names, source IDs, routing values and person/security data out of output; count routing rows without claiming an archive exists.
- [x] Bound inspection to 10,000 rows and protect against oversized source fields; fail without partial output on schema/dependency/limit errors.
- [x] Keep `review_required` even for clean/empty sources; create no cohorts, courses, roles, enrollments or payments and invent no missing business inputs.
- [x] Verify actual CLI execution against PostgreSQL-enforced read-only fixtures and source fingerprints, including drift, privacy, invalid data, empty input and limits.
- [x] Pass `make check`, the full race-enabled PostgreSQL/Redis integration suite, and an additional actual CLI run against a source built from unchanged pinned V1 SQL migrations.
- [x] Document the inspection contract and the remaining signed cohort/course review inputs; no HTTP or database schema change.
- [x] Commit and publish verified implementation as `4fee98a1832c1d50838c920a1c79d2a231670d79`, PR #175; exact-head backend, migrations and integration CI pass.
- [x] Implement signed read-only Academy catalogue configuration preflight — PR #176.
- [ ] Implement subsequent reviewed catalogue persistence, curriculum and instructor-assignment history. Preflight is not import approval or completed migration.

## Completion evidence — Academy cohort inspection

- `make check` and the final `make test-integration` rerun passed. The initial database attempt was blocked because Compose services were stopped; existing PostgreSQL/Redis services were started with volumes preserved before successful verification.
- Actual compiled CLI ran with `default_transaction_read_only=on` and a deliberately unusable target URL, proving no target connection is required.
- Synthetic source cases verified active/onboarding/graduated/unknown counters, overlapping invalid-input reasons, stable checksums, routing-value checksum drift without disclosure, unchanged source fingerprints, dirty schema/unexpected-column rejection, empty sources, 10,001-row rejection and oversized-field rejection.
- Additional race-enabled CLI test passed using all unchanged pinned V1 SQL migrations. Seeded cohort-week dependencies were cleared only inside the automatically created temporary test fixture; no V1 repository or operational database was modified.
- Local PostgreSQL remained migration 38, dirty=false, with zero remaining temporary test databases. No Academy records were imported.
- GitHub CI run 35019336212 passed backend, migrations and integration on exact head `4fee98a1832c1d50838c920a1c79d2a231670d79`.
- This is real operator CLI/database verification, not browser testing: there is no new HTTP surface.
- PR #175 was reviewed and merged by the user. MIG-003 stays open / In Progress.

## Acceptance criteria — published Academy catalogue preflight increment

- [x] Add signed `validate-academy-catalogue` with no apply mode; bind exact bytes, pinned source snapshot, actor, namespace, cutover, expiry and isolated target.
- [x] Require complete cohort coverage, reviewed schedule/capacity/lifecycle inputs and one DevOps course configuration per source cohort.
- [x] Require explicit tuition and installment enablement; validate live Academy model bounds without fabricating missing business data.
- [x] Check imported owner references without claiming account activation, instructor access, employment or curriculum approval.
- [x] Require Identity-import and Academy cohort/course actor permissions; reject existing target catalogue identities/codes and legacy mapping reservations.
- [x] Read source and target in repeatable-read/read-only transactions; generate no receipts, journals, invitations, grants, archives or domain records.
- [x] Bound review size/count and reject ambiguous, unknown, duplicate or trailing JSON; return sanitized aggregate reports.
- [x] Verify the actual signed CLI against PostgreSQL with enforced read-only connections and unchanged source/target fingerprints, including failure paths.
- [x] Pass `make check`, full race-enabled PostgreSQL/Redis integration tests, and an additional CLI test against unchanged pinned V1 SQL migrations.
- [x] Publish code and operator documentation in commit `30627377dbb04a117f4fd4ce063c7b3cd8576ce1`, PR #176, with passing exact-head CI.
- [ ] Complete curriculum/lifecycle, historical instructor-assignment and archive review, followed by actual catalogue persistence and remaining migration stages.

## Completion evidence — Academy catalogue preflight (2026-09-16)

- `make check` passed formatting, vet, OpenAPI validation, unit tests and all command builds. `make test-integration` passed the full race-enabled PostgreSQL/Redis suite.
- Actual compiled CLI consumed exact signed JSON/signature files and a separately trusted Ed25519 key after a real Identity principal import. Source and target connections both enforced `default_transaction_read_only=on`.
- Repeated success preserved source and target fingerprints. Missing tuition, zero capacity, unknown owner, absent operator permission, source-review mismatch, routing checksum drift, wrong target, existing cohort and reserved legacy mapping were rejected.
- An imported pending/unverified owner deliberately passes the reference-only check; reports explicitly retain `instructor_access_verified=false` and `curriculum_review_required=true`. This does not authorize that owner or publish a course.
- Unit tests cover signature tampering, ambiguous JSON, unsupported scopes/versions, expiry, duplicate reviews, deterministic IDs, onboarding boundaries, graduation, pricing/installment errors and invalid chronology.
- Additional race-enabled actual CLI verification passed with the source built from all unchanged pinned V1 SQL migrations. V1 remained unchanged.
- Local PostgreSQL remains migration 38, dirty=false, with zero temporary test databases. No SQL migration or HTTP surface changed, and no operational Academy rows were imported.
- GitHub CI run 35072185524 passed backend, migrations and integration on exact head `30627377dbb04a117f4fd4ce063c7b3cd8576ce1`.
- This is operator CLI/database verification, not browser testing. PR #176 was reviewed and merged by the user. MIG-003 remains OPEN / In progress.

## Acceptance criteria — published Academy curriculum inspection increment

- [x] Add the actual `inspect-academy-curriculum CUTOVER_RFC3339` operator command with explicit nonfuture cutover validation.
- [x] Inspect all eleven cohort-week fields and parent cohort ID/creation references in a pinned-schema repeatable-read/read-only source snapshot, without a target connection.
- [x] Generate a deterministic content checksum and aggregate diagnostics for IDs, parent references, week title/order, timestamp fallbacks and material links.
- [x] Reuse Academy domain bounds; count malformed material entries without silently dropping content or renumbering weeks.
- [x] Distinguish transcript archive, recording/session matching, assignment instructions and due-date review work; do not claim those downstream adapters are implemented.
- [x] Bound source row counts, per-row and total bytes before fetching content; fail without partial reports on schema/dependency/limit errors.
- [x] Keep names, IDs, URLs and raw content out of reports; retain review-required status and false approval/archive/write/full-migration flags.
- [x] Verify actual CLI execution against PostgreSQL-enforced read-only fixtures, no-write fingerprints, drift and input-limit failure paths.
- [x] Pass `make check`, full race-enabled PostgreSQL/Redis integration tests, and an additional actual CLI test built from unchanged pinned V1 SQL migrations.
- [x] Document interpretation and remaining scope; commit/publish as `204cbe537d83b653cd1aa078a8f5d62d81bbcc48`, PR #177, with passing exact-head CI.
- [x] Implement signed migration-time curriculum approval and instructor-assignment decision validation — PR #178. V1 audit history is not fabricated.
- [x] Implement durable approval/assignment/catalogue persistence after resolving downstream review inputs. Implemented for supported catalogue inputs in PRs #179–#180; unsupported stages remain blocked.

## Completion evidence — Academy curriculum inspection (2026-09-16)

- `make check` passed formatting, vet, OpenAPI validation, unit tests and all command builds. `make test-integration` passed the full race-enabled PostgreSQL/Redis suite.
- Actual compiled CLI used `default_transaction_read_only=on` and an unusable target URL. Source fingerprints stayed unchanged.
- Real PostgreSQL cases covered stable snapshots, transcript and parent-fallback timestamp checksum drift, invalid HTTP material links, missing week positions, empty cohorts, null-date fallback counters, and separate transcript/recording/instruction/due-date counts.
- Dirty schema, an unexpected source column, a row over 1 MiB, 10,001 weeks and aggregate source content over 64 MiB were rejected without partial output.
- Unit tests cover malformed/null material arrays and entries, unsafe link shapes, duplicate/unknown JSON fields, week bounds, absent parents, future/reversed timestamps and repeated source IDs/positions.
- Additional race-enabled CLI verification passed with the temporary source built from all unchanged pinned V1 SQL migrations. V1 remained unchanged.
- Local PostgreSQL remains migration 38, dirty=false, with zero temporary test databases. No SQL or HTTP changes and no operational Academy writes.
- GitHub CI run 35073817133 passed backend, migrations and integration on exact head `204cbe537d83b653cd1aa078a8f5d62d81bbcc48`.
- This is real operator CLI/database verification, not browser or actual operational source rehearsal. PR #177 was reviewed and merged by the user. MIG-003 remains OPEN / In progress.

## Acceptance criteria — published migration-time curriculum review increment

- [x] Document the user-approved policy: new migration-time administrator approval and instructor assignments, preserving original content timestamps without manufacturing V1 audit history.
- [x] Add signed `validate-academy-curriculum` with explicit per-cohort approval and instructor confirmation, embedded catalogue input and curriculum checksum/count binding.
- [x] Require a post-cutover, nonfuture approval time and explicit lead/assistant author assignment role; reject self-review, absent/false decisions and unknown historical fields.
- [x] Revalidate catalogue/model/source constraints; reject invalid, empty or noncontiguous curriculum content even when its checksum was signed.
- [x] Require current actor import/cohort/course/review permissions and imported, active, verified instructors/authors with curriculum-management permission.
- [x] Keep database checks read-only; distinguish current eligibility from granted access and a validated attestation from a durable approval record.
- [x] Retain separate unresolved archive, recording, assignment and due-date counters without certifying those downstream adapters.
- [x] Verify actual signed CLI behavior with PostgreSQL-enforced read-only connections and unchanged source/target fingerprints.
- [x] Pass `make check`, the full race-enabled PostgreSQL/Redis suite and an additional CLI run against unchanged pinned V1 SQL migrations.
- [x] Commit/publish code, policy and operator documentation as `a5979ce6f5a5a5d38a83c40f6fea9061d7ac3eb3`, PR #178, with passing exact-head CI.
- [x] Implement durable approval/assignment/catalogue persistence with atomic provenance, source/eligibility rechecks and safe replay. This read-only version cannot authorize writes. Implemented for supported catalogue inputs in PRs #179–#180; unsupported stages remain blocked.

## Completion evidence — migration-time curriculum review

- `make check` passed formatting, vetting, OpenAPI validation, unit tests and all command builds. `make test-integration` passed the full PostgreSQL/Redis race-detector suite.
- The actual compiled CLI consumed exact signed JSON/signature files with a separately trusted Ed25519 public key after a real Identity import. Source and target connections enforced `default_transaction_read_only=on`.
- Pending/unverified imported owners were blocked; activation alone was insufficient without current curriculum-management permission. Eligible validation and repeat validation succeeded without writes. Later suspension and removal of administrator review permission blocked validation.
- Source content drift was rejected until explicitly re-signed; a re-signed noncontiguous curriculum still failed. Transcript archive obligations remained visible even on successful approval validation.
- Unit tests covered signature tampering, duplicate/unknown/trailing JSON, unsupported scopes/versions/history fields, approval dates, explicit assent, author roles, self-review and snapshot bounds.
- Additional race-enabled CLI verification passed using the unchanged pinned V1 SQL migrations to build an isolated source fixture. No operational V1 data or repository was changed.
- Main local PostgreSQL remains schema 38, dirty=false, with zero remaining temporary test databases. No schema or HTTP change was needed.
- GitHub CI run 35151699295 passed backend, migrations and integration on exact head `a5979ce6f5a5a5d38a83c40f6fea9061d7ac3eb3`.
- Documented signing trust, immutable-source expectation and separate snapshot limitations: validation is not a cross-stage lock, durable approval, access grant or login test. Persistence must revalidate and record new decisions atomically without backdating them.
- PR #178 was reviewed and merged by the user. MIG-003 remains OPEN / In progress.

## Acceptance criteria — published durable Academy approval increment

- [x] Add separate `record-academy-approval` requiring a newly signed version-2 review and ungranted `academy.legacy_approval.record` permission; version 1 remains read-only.
- [x] Add reversible migration 39 for immutable exact signed review bytes, signature, public key, actor/run and approval/record times, without Academy-to-Identity database foreign keys.
- [x] Repeat preflight, then stabilize Identity authorization with bounded locks and recheck current actor/instructor eligibility in the recording transaction.
- [x] Record one attestation atomically; exact replay creates no row and changed same-run evidence fails.
- [x] Create no catalogue, curriculum, instructor assignment, role, invitation, outbox event or ETL-completion checkpoint.
- [x] Verify actual CLI write denial, rollback, replay, immutability, stored signature, concurrency, lock timeout and populated migration down/up against PostgreSQL.
- [x] Pass `make check`, `make test-migrations`, full race-enabled PostgreSQL/Redis integration and an additional CLI run using the unchanged pinned V1 migration tree.
- [x] Document restricted audit-data retention, exact-byte replay, new-run expiry/key renewal, downgrade consequences and later importer obligations.
- [x] Commit/publish as `a2f8bb3e13e8736274ef4c527f7bc4fb65a8e5b1`, PR #179, with passing exact-head CI.
- [x] Consume/revalidate approval in atomic catalogue/curriculum/instructor-assignment persistence with mappings, import receipts and safe replay. Recording approval evidence is not catalogue import. Implemented for supported catalogue inputs in PRs #179–#180; unsupported stages remain blocked.

## Completion evidence — durable Academy approval records (2026-09-23)

- Final `make check`, `make test-migrations` and `make test-integration` passed. The migration suite caught an initial cross-module foreign key; it was removed, preserving the existing no-Academy-to-Identity-FK boundary before successful reruns.
- Docker Desktop/services were initially stopped. Existing Compose PostgreSQL/Redis services were restarted with volumes preserved; ports remain 5435/6380.
- Actual compiled CLI tests used signed review files and a read-only source. Version-1 write attempts, absent write permission, changed intent, suspended owners and bounded authorization-lock waits failed safely.
- An injected database insert failure left zero records. First successful recording retained verifiable exact bytes/signature/public key; replay wrote no row. UPDATE/DELETE attempts were rejected.
- Two independent CLI processes racing on a fresh run produced one recorded result and one replay, with exactly one new approval and unchanged operational-table fingerprints.
- Populated migration 39 down/up removed only approval metadata/permission; operational records remained unchanged. Additional race-enabled CLI testing used V1 SQL tree `7963bd08d15a4603fd9a97c52ca65ae7fdfd3f30`, matching the pinned manifest; the V1 checkout was not modified.
- Local `cmd/migrate up` and `version` succeeded: schema 39, dirty=false. Zero local approval records, zero grants of the new permission and zero temporary test databases remained.
- GitHub backend, migrations and integration CI passed on exact head `a2f8bb3e13e8736274ef4c527f7bc4fb65a8e5b1`, run 35858281382.
- No new HTTP surface: verification used the real operator executable and databases, not a browser. PR #179 was reviewed and merged by the user. MIG-003 remains OPEN / In progress.

## Acceptance criteria — published Academy catalogue persistence increment

- [x] Require a separately signed version-3 apply review, matching recorded version-2 approval and trusted key; earlier signatures cannot grant instructor access.
- [x] Atomically persist cohorts, configured DevOps courses, lead/optional assistant assignments, approved curriculum/reviews, weeks/material links, legacy mappings and a completed import journal.
- [x] Preserve source content dates and documented null-date fallbacks; use explicit new migration-time approval/assignment/publication decisions rather than invented historical audit events.
- [x] Stabilize authorization and catalogue state with bounded locks; reject missing approval, ineligible owners, conflicting provenance and source drift.
- [x] Serialize independent CLI imports and preserve subsequent edits, revocations and suspension on exact replay, without recreating missing graph/provenance.
- [x] Fail closed for unsupported routing/transcript archive, recording, assignment-instruction and due-date obligations; never silently discard them.
- [x] Verify with the actual compiled CLI and real PostgreSQL, commit/publish the increment, and pass exact-head GitHub CI before checking these scoped boxes.

## Completion evidence — Academy catalogue persistence (2026-09-24)

- Commit `b440685c8ad9e4b18ed7c0326dc4e48b597a5cb4`; PR #180 (reviewed and merged by the user).
- `make check`, `make test-migrations`, and full race-enabled `make test-integration` passed locally, including CLI tests with the actual read-only V1 SQL migration tree `7963bd08d15a4603fd9a97c52ca65ae7fdfd3f30`.
- Real CLI verification covered active/graduated cohorts, distinct/same lead-author, source timestamp fallbacks, old-version denial, missing/mismatched approval, suspended owner, changed source, unsupported obligations, injected rollback, and two independent processes converging on one import plus one replay.
- Later course edits, assistant revocation and account suspension survived replay; removing current actor permission blocked replay. No historical outbox events were emitted.
- Normal local DB stayed schema 39, dirty=false, with zero approval rows; zero temporary test databases remained. No new schema/HTTP contract was needed. V1 was unchanged.
- Initial CI exposed a fixture-only text/integer ID predicate mismatch; fixed it and reran the compiled CLI with both actual V1 SQL and CI fixture modes, plus the full CI-mode integration suite locally.
- GitHub backend, migrations and integration CI passed on the exact commit above (run 36003854833).
- This is a supported catalogue-only rehearsal stage, not arbitrary full Academy/V1 migration. Remaining archive/session/assignment adapters and the parent migration completion remain outstanding. MIG-003 stays OPEN / In progress.
- [Operator contract](https://github.com/Kybern-Nexus/kybern-api/blob/b440685c8ad9e4b18ed7c0326dc4e48b597a5cb4/docs/migration/academy-catalogue-import.md).

## Acceptance criteria — published restricted Academy archive increment

- [x] Record the user-approved encrypted, migration-administrator-only 180-day policy explicitly in signed archive configuration; reject missing/different retention or access classifications.
- [x] Export only non-null Telegram routing values and curriculum transcripts, including empty strings, from matching read-only source snapshots; never include passwords, tokens or unrelated source values.
- [x] Encrypt values, identifiers and signed review with AES-256-GCM/random nonces and separate key custody; require private directories/files and no-replace publication.
- [x] Require current named-actor migration permissions for export; emit aggregate metadata/ciphertext checksum only and perform no target DB writes.
- [x] Preserve ciphertext/deadline on exact replay; reject source/policy drift, wrong keys, tampering, unsafe modes/symlinks and conflicting files.
- [x] Refuse verification at expiry and purge before expiry; authenticate and purge at the exact 180-day boundary, even after source-pin changes.
- [x] Verify the actual CLI with real PostgreSQL in both CI and actual-V1-SQL fixture modes; commit, publish and pass exact-head CI.

## Completion evidence — restricted Academy archives (2026-09-24)

- Commit `fd6bc2eaf6e1c608921c078ad853596c77f42b6b`; PR #181 (reviewed and merged by the user).
- `make check`, `make test-migrations`, and full race-enabled integration suites passed locally in CI and actual-V1-SQL fixture modes. V1 SQL tree: `7963bd08d15a4603fd9a97c52ca65ae7fdfd3f30`.
- Compiled CLI exercised authorized encrypted export/replay/verification, early-purge denial, source/policy drift and suspended-actor rejection, preserving target-table fingerprints. Decryption in the isolated test confirmed the field allow-list; the fixture included Unicode/newline and empty-string content.
- Focused tests passed for tamper/wrong-key rejection, private modes/symlinks, concurrent no-replace export, exact expiry/purge, unchanged replay deadlines and maintenance after source-pin changes.
- Local DB remains schema 39, dirty=false, zero approval rows and zero temporary test databases. Only synthetic artifacts were exported; V1 was unchanged.
- GitHub backend, migrations and integration CI passed on the exact commit above, run 36054005844.
- No public API, new schema, operational grants, notifications or historical events. No scheduler was installed: supervised cleanup, production storage/key custody and backup expiry remain rollout prerequisites. Catalogue archive-proof binding remains pending, so archive-bearing catalogue imports still fail closed.
- MIG-003 remains OPEN / In progress.
- [Archive policy/operator guide](https://github.com/Kybern-Nexus/kybern-api/blob/fd6bc2eaf6e1c608921c078ad853596c77f42b6b/docs/migration/academy-restricted-archive.md).


## Acceptance criteria — published Academy archive-proof binding

- [x] Require separately signed version-4 apply proof with archive UUID and ciphertext checksum; preserve version-3 behavior.
- [x] Verify private encrypted file, independent signature, actor/namespace/source/target/snapshot binding and unchanged 180-day retention.
- [x] Compare every archived routing/transcript record to reviewed source content; reject omissions, additions and substitutions, not merely count mismatches.
- [x] Recheck proof under current authorization and before transaction completion; bind it into the existing atomic journal and preserve safe replay.
- [x] Keep recordings, assignments and due dates blocked; document filesystem/DB atomicity and production custody/lifecycle limits.
- [x] Verify real CLI/database behavior, commit/publish and pass exact-head CI before checking these scoped boxes.

## Completion evidence — catalogue archive proof (2026-09-24)

- Commit `5f3d1dcaf00c666816da6a58df1d1952175f7272`; PR #182 (reviewed and merged by the user).
- `make check`, full race-enabled PostgreSQL/Redis integration and reversible migration tests passed.
- Actual compiled CLI passed in CI and unchanged V1-SQL fixture modes: missing archive/key, wrong checksum, correctly re-encrypted forged transcript, source drift, unsupported obligations, injected rollback, concurrent import/replay and preservation of later edits/revocation/suspension.
- Focused tests cover metadata binding, wrong keys, omitted/extra/duplicate records, exact retention expiry and still-retained archives after export-review expiry.
- GitHub backend, migrations and integration CI passed on the exact head above, run 36063488233.
- Normal DB: schema 39, dirty=false, zero approval rows and temporary test databases. V1 unchanged; only synthetic artifacts. No new schema/HTTP API or production migration.
- [Operator contract and boundaries](https://github.com/Kybern-Nexus/kybern-api/blob/5f3d1dcaf00c666816da6a58df1d1952175f7272/docs/migration/academy-catalogue-import.md#archive-proof). MIG-003 remains OPEN / In progress.


## Published assignment inspection — 2026-09-25

- [x] Add bounded read-only assignment inspection with one consistent source snapshot, checksum, privacy-safe counts and no target connection.
- [x] Identify definition candidates, missing instructions/dates, cohort/reference/grade issues and media-review needs without inventing policy or unblocking imports.
- [x] Verify real CLI behavior, commit/publish and pass exact-head CI.

Commit `cec068dfe42d432fd148b86df0d1e3299fde4094`; PR #183 was reviewed and merged. `make check`, full race integration, migration tests and actual-V1-SQL CLI verification passed. CI 36108238974 passed backend/migrations/integration on that head. Tests cover source fingerprints, drift, privacy, duplicates/orphans, grade/timestamp diagnostics, empty sources and row/byte limits. Main DB remains clean schema 39; no approvals or test DBs remain. V1 unchanged; synthetic data only. MIG-003 stays In Progress.

[Full scope, limitations and verification](https://github.com/Kybern-Nexus/kybern-api/blob/cec068dfe42d432fd148b86df0d1e3299fde4094/docs/migration/academy-assignment-inspection.md).

## Source

[Kybern Platform V2 implementation plan](https://github.com/Kybern-Nexus/kybern-api/blob/main/docs/implementation/plan.md)

[Scoped importer contract](https://github.com/Kybern-Nexus/kybern-api/blob/main/docs/migration/import-runner.md)

[Identity principal-review contract](https://github.com/Kybern-Nexus/kybern-api/blob/main/docs/migration/identity-principal-review.md)

[Identity principal-import contract](https://github.com/Kybern-Nexus/kybern-api/blob/agent/mig-003-identity-import/docs/migration/identity-principal-import.md)

[Reviewed Identity role-import contract](https://github.com/Kybern-Nexus/kybern-api/blob/agent/mig-003-identity-roles/docs/migration/identity-role-import.md)

[Identity email delivery and frontend handoff](https://github.com/Kybern-Nexus/kybern-api/blob/agent/mig-003-identity-delivery/docs/migration/identity-email-delivery.md)


[Identity readiness operator guide](https://github.com/Kybern-Nexus/kybern-api/blob/a5bc56cc3c1c3134549646233896329734ecff93/docs/migration/identity-readiness.md)

[Workforce roster review guide](https://github.com/Kybern-Nexus/kybern-api/blob/295cb88d7abf4466355ced38f88bb601a4afee5f/docs/migration/workforce-roster-review.md)

[Workforce roster import guide](https://github.com/Kybern-Nexus/kybern-api/blob/9ce96c50761a1160be078e749bbdfc6238b547ca/docs/migration/workforce-roster-import.md)

[Academy cohort inspection guide](https://github.com/Kybern-Nexus/kybern-api/blob/4fee98a1832c1d50838c920a1c79d2a231670d79/docs/migration/academy-cohort-inspection.md)

