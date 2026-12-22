# Kybern Platform V2 — Implementation Plan

## Purpose

This is the durable implementation tracker for `kybern-api`.

It must be updated whenever a task:

- Starts
- Is completed
- Becomes blocked
- Changes scope
- Produces a new architecture decision

## Status Legend

| Status | Meaning |
|---|---|
| `TODO` | Ready or waiting for a dependency |
| `IN PROGRESS` | Actively being implemented |
| `BLOCKED` | Cannot proceed without a recorded dependency or decision |
| `DONE` | Implemented and verified |
| `DEFERRED` | Intentionally outside the current delivery sequence |

## Scope Rules

- The current portfolio repository is V1 and remains unchanged.
- `kybern-api` is the backend platform repository.
- Frontend applications use separate repositories.
- All public backend traffic enters through the API Gateway.
- CMP and Guardrail are independent products and are excluded.
- V2 begins as a modular monolith.
- A module is extracted only for demonstrated scaling, security, deployment, or
  ownership needs.

## Definition of Done

A task is `DONE` only when:

- Production code is implemented.
- Relevant unit and integration tests pass.
- Formatting, vetting, and builds pass.
- Database changes have reversible migrations.
- API changes update the OpenAPI contract.
- Operational logs and metrics are considered.
- Architecture documentation is updated when boundaries change.
- No unrelated repository is modified.
- Verified work is committed and published to GitHub for review.

---

# Milestone 0 — Architecture and Repository Baseline

Goal: establish the approved V2 scope and a testable repository skeleton.

| ID | Task | Status | Evidence |
|---|---|---|---|
| ARC-001 | Create separate `kybern-api` repository | DONE | Repository initialized on `main` |
| ARC-002 | Define V2 product scope | DONE | `docs/architecture/overview.md` |
| ARC-003 | Define domain ownership | DONE | `docs/architecture/domain-boundaries.md` |
| ARC-004 | Define separate frontend repository strategy | DONE | `docs/architecture/repository-strategy.md` |
| ARC-005 | Exclude CMP and Guardrail | DONE | ADR-0005 |
| ARC-006 | Establish API Gateway boundary | DONE | ADR-0006 |
| ARC-007 | Create initial event catalogue | DONE | `docs/architecture/event-catalogue.md` |
| ARC-008 | Create V1 capability migration matrix | DONE | `docs/migration/v1-capability-matrix.md` |
| ARC-009 | Enforce cross-module import rules | DONE | `internal/architecture/architecture_test.go` |

Exit criteria: complete.

---

# Milestone 1 — Platform Foundation

Goal: provide reliable persistence, migrations, edge controls, events, and
integration testing before business features are implemented.

| ID | Task | Status | Depends on |
|---|---|---|---|
| FND-001 | Runnable API Gateway and worker processes | DONE | ARC-006 |
| FND-002 | PostgreSQL pool, transaction helpers, and readiness checks | DONE | FND-001 |
| FND-003 | Dedicated `cmd/migrate` executable | DONE | FND-002 |
| FND-004 | Validate schema migrations against a real PostgreSQL instance | DONE | FND-003 |
| FND-005 | Transactional outbox repository and atomic enqueue API | DONE | FND-002 |
| FND-006 | Concurrent-safe outbox claiming with bounded retries | DONE | FND-005 |
| FND-007 | Worker registration, shutdown, and failed-event handling | DONE | FND-006 |
| FND-008 | Redis adapter with optional-dependency health behaviour | DONE | FND-002 |
| FND-009 | Distributed Gateway rate limiting | DONE | FND-008 |
| FND-010 | Gateway session middleware using an Identity verification port | DONE | IDN-006 |
| FND-011 | Standard API success/error envelopes | DONE | FND-001 |
| FND-012 | OpenAPI baseline and compatibility validation | DONE | FND-011 |
| FND-013 | Integration-test harness for PostgreSQL and Redis | DONE | FND-002, FND-008 |
| FND-014 | CI migration and integration-test jobs | DONE | FND-013 |
| FND-015 | Metrics and trace-context foundation | DONE | FND-001 |

Exit criteria:

- Gateway, worker, and migration processes build.
- Empty-database migrations succeed in CI.
- PostgreSQL failure makes readiness fail.
- Redis failure does not corrupt or hide durable state.
- Outbox events survive restarts and duplicate delivery.
- Rate limits work across multiple Gateway instances.

---

# Milestone 2 — Identity and Access

Goal: create one identity system for administrators, students, instructors, and
future product users.

| ID | Task | Status | Depends on |
|---|---|---|---|
| IDN-001 | Record authentication and session ADR | DONE | FND-002 |
| IDN-002 | Define user, role, permission, credential, and session models | DONE | IDN-001 |
| IDN-003 | Create `auth` schema migrations | DONE | IDN-002, FND-003 |
| IDN-004 | Implement user and credential repositories | DONE | IDN-003 |
| IDN-005 | Implement Argon2id hashing and transitional bcrypt verification | DONE | IDN-002 |
| IDN-006 | Implement durable session creation, verification, rotation, and revocation | DONE | IDN-004 |
| IDN-007 | Implement login, logout, refresh, and current-user use cases | DONE | IDN-005, IDN-006 |
| IDN-008 | Implement secure cookie policy in the Gateway | DONE | IDN-007 |
| IDN-009 | Implement roles and permission evaluation | DONE | IDN-004 |
| IDN-010 | Implement privileged invitations and first-login password change | DONE | IDN-007, IDN-009 |
| IDN-011 | Implement password reset and email verification | DONE | IDN-007 |
| IDN-012 | Publish Identity OpenAPI contracts | DONE | IDN-007, FND-012 |
| IDN-013 | Add audit events and security telemetry | DONE | IDN-007, FND-005 |
| IDN-014 | Add API and end-to-end Identity tests | DONE | IDN-012 |

Exit criteria: complete.

- Admin and student identities use one authentication system.
- Sessions are revocable and safely rotated.
- Credentials never appear in logs or API responses.
- V1 bcrypt hashes can transition without forcing password resets.
- Gateway authentication and module authorization are demonstrably separate.

---

# Milestone 3 — Paid Enrollment Vertical Slice

Goal: validate the architecture with one complete business journey across
Identity, Academy, Billing, Admin, events, and notifications.

| ID | Task | Status | Depends on |
|---|---|---|---|
| ENR-001 | Define course, cohort, application, and enrollment models | DONE | Milestone 2 |
| ENR-002 | Create initial `academy` schema migrations | DONE | ENR-001 |
| ENR-003 | Implement course and cohort administration | DONE | ENR-002 |
| ENR-004 | Implement Academy application and enrollment workflows | DONE | ENR-002 |
| BIL-001 | Define payment, transaction, receipt, and allocation models | DONE | Milestone 2 |
| BIL-002 | Create initial `billing` schema migrations | DONE | BIL-001 |
| BIL-003 | Implement Paystack adapter and payment initialization | DONE | BIL-002 |
| BIL-004 | Implement signed, idempotent Paystack webhook processing | DONE | BIL-003, FND-005 |
| BIL-005 | Publish `billing.payment.received.v1` | DONE | BIL-004 |
| ENR-005 | Activate enrollment and student Identity from verified payment events | DONE | BIL-005 |
| ENR-006 | Send secure account-setup and enrollment notification through Platform ports | DONE | ENR-005 |
| ENR-007 | Publish OpenAPI contracts for the vertical slice | DONE | ENR-003, ENR-006 |
| ENR-008 | Add full integration and end-to-end tests | DONE | ENR-007 |

Exit criteria:

```text
Admin creates a cohort and its courses
→ admin assigns an instructor to every course
→ instructor submits curriculum and admin approves it
→ applicant registers, selects a published course, and receives a bounded seat reservation
→ Paystack payment completes
→ Billing records the transaction
→ outbox delivers PaymentReceived
→ Academy idempotently confirms the reserved seat and activates enrollment
→ Identity provisions student access with a one-time setup secret
→ the setup and enrollment notification is sent without emailing a password
→ student can access the selected course within the cohort
```

---

# Milestone 4 — Academy Feature Parity

Goal: migrate all implemented Academy V1 behaviour in cohesive increments.

| ID | Feature group | Status |
|---|---|---|
| ACY-001 | Curriculum weeks and materials | DONE |
| ACY-002 | Class sessions, recordings, and rescheduling | DONE |
| ACY-003 | Attendance | DONE |
| ACY-004 | Assignments, files, grading, scores, and feedback | DONE |
| ACY-005 | Break-It Labs, submissions, review, and winners | DONE |
| ACY-006 | Discussion threads, replies, reactions, mentions, and media | DONE |
| ACY-007 | Notifications and preferences | DONE |
| ACY-008 | Installments, payment locks, and manual payments | DONE |
| ACY-009 | Disciplinary workflows | DONE |
| ACY-010 | Capstones, graduation, and alumni | DONE |
| ACY-011 | Academy reporting and administration projections | DONE |

Every group includes migrations, application rules, Gateway routes, OpenAPI,
unit tests, integration tests, audit events, and telemetry.

---

# Milestone 5 — Public Website and Consulting Support

Goal: support the separate main website without absorbing independent products.

| ID | Task | Status |
|---|---|---|
| CNT-001 | Public profile and project metadata | DONE |
| CNT-002 | Blog metrics, comments, likes, and moderation | DONE |
| CON-001 | Consulting lead capture | DONE |
| CON-002 | Lead administration workflow | DONE |
| CON-003 | Contact and notification delivery | DONE |
| CNT-003 | Public API caching and invalidation | DONE |

CMP data and Guardrail product logic remain excluded.

---

# Milestone 5A — Workforce and Independent Product Access

Goal: model Kybern's workforce lifecycle and the secure access boundary that
future independently deployed internal products can consume without absorbing
their users, resources, or infrastructure into V2.

| ID | Task | Status | Depends on |
|---|---|---|---|
| WFM-001 | Record Workforce and independent-product access ADR | DONE | Milestone 5 |
| WFM-002 | Define Workforce member, arm-membership, lifecycle, and product-access models | DONE | WFM-001 |
| WFM-003 | Create reversible `workforce` schema migrations | DONE | WFM-002, FND-003 |
| WFM-004 | Implement Workforce repositories and lifecycle use cases | DONE | WFM-003 |
| WFM-005 | Implement staff invitations and auditable application-access administration | DONE | WFM-004, IDN-009, IDN-010 |
| WFM-006 | Publish Workforce administration Gateway and OpenAPI contracts | DONE | WFM-005, FND-012 |
| WFM-007 | Add Workforce events, telemetry, integration, and end-to-end tests | DONE | WFM-006, FND-005 |

Exit criteria:

- A stable Identity user may hold multiple time-bounded Kybern arm
  memberships through one active Workforce relationship.
- Staff onboarding does not create a second credential system or expose
  Identity tables to Workforce.
- Internal-product entry requires both active Workforce state and an explicit
  namespaced Identity grant.
- Offboarding revokes staff-only authority without deleting unrelated student,
  instructor, alumni, or other product records.
- Client organizations, client credentials, and client/project assignments
  remain owned by CMP or another independent product.
- No independent product reads the Kybern API database or reuses its opaque
  browser sessions; concrete federation remains a future versioned contract.

---

# Milestone 6 — V1 Data Migration

Goal: prove repeatable, reconciled migration before production cutover.

| ID | Task | Status |
|---|---|---|
| MIG-001 | Complete field-level V1-to-V2 mappings | DONE |
| MIG-002 | Implement legacy-ID mapping storage | DONE |
| MIG-003 | Build repeatable extract/transform/load tooling | IN PROGRESS |
| MIG-004 | Build financial reconciliation reports | IN PROGRESS |
| MIG-005 | Build media migration and validation manifest | IN PROGRESS |
| MIG-006 | Create sanitized rehearsal snapshot | IN PROGRESS — [synthetic starter and restore checks](../migration/sanitized-rehearsal-snapshot.md) |
| MIG-007 | Run first full migration rehearsal | TODO |
| MIG-008 | Resolve discrepancies and run second rehearsal | TODO |
| MIG-009 | Write cutover and rollback runbooks | TODO |
| MIG-010 | Execute controlled production cutover | TODO |

---

# Milestone 7 — Production Platform

Goal: operate V2 securely and reliably on AWS.

| ID | Task | Status |
|---|---|---|
| OPS-001 | Terraform environment and remote-state strategy | PARTIAL — kybern-infra modules, staging tfvars and encrypted/versioned S3 state with native locking applied; production root remains pending |
| OPS-002 | Networking, security groups, and VPC endpoints | TODO |
| OPS-003 | ECS API Gateway and worker services | TODO |
| OPS-004 | Aurora PostgreSQL and migration task | TODO |
| OPS-005 | ElastiCache Redis | TODO |
| OPS-006 | S3 media storage | PARTIAL — private assignment adapter, upload/read contract and UI implemented; Terraform staging bucket and prefix-scoped runtime policy applied; orphan cleanup and live storage acceptance remain ([scope](../architecture/assignment-media.md)) |
| OPS-007 | SES and notification configuration | TODO |
| OPS-008 | ECR and deployment pipelines | PARTIAL — Terraform ECR/OIDC applied and first three-image EC2 staging release deployed; main-only environments configured; workflow PR merge and OIDC publication acceptance pending |
| OPS-009 | CloudFront, WAF, Route 53, and certificates | PARTIAL — staging operator-managed Cloudflare DNS, three-domain certificate and isolated Nginx routes live; all three HTTPS routes checked; production edge architecture undecided |
| OPS-010 | CloudWatch logs, metrics, alarms, and traces | TODO |
| OPS-011 | Backup, restore, and disaster-recovery rehearsal | PARTIAL — staging pre-migration/daily S3 backups running; S3 backup restored into isolated review database at clean schema 53 with account/Workforce records present; ongoing retention/alerts and production recovery design pending |
| OPS-012 | Security and cost review | TODO |

---

# Separate Frontend Delivery Tracks

These repositories are coordinated through OpenAPI and versioned packages but
are not implemented inside `kybern-api`.

## `kybern-ui`

- Design tokens
- Accessible primitives
- Forms and validation presentation
- Theme and branding
- Package publishing and visual regression tests

## `kybern-web`

- Public website
- Consulting
- Blog
- Projects and case studies
- Contact and lead capture

## `kybern-academy-web`

- Academy public pages
- Authentication
- Student dashboard
- Learning, billing, labs, discussions, and alumni

## `kybern-admin-web`

- Platform administration
- Academy operations
- Billing and migration reconciliation views
- Monitoring, audit, and replay controls

---

# Current Work

Integration baseline (2026-12-22): main contains media staging PR #243 as `66ed1d5`. This binding increment raises the reviewed rehearsal target to clean schema 58; the main local baseline stays schema 50. See [local schema reconciliation](../migration/local-schema-reconciliation.md). Previous increments retain their historical version numbers.

Current milestone: **Milestone 6 — V1 Data Migration**

Current task: **MIG-005 — Build media migration and validation manifest**

Current increment: **Bind and serve verified private historical assignment files**.
After #243 merged to main as `66ed1d5`, schema 58 adds immutable file bindings
and owner-only downloads. A fresh approval binds copied bytes to exact original
result positions while preserving schema-57 staging provenance. Live AWS
acceptance, other media families and full-source rehearsal remain pending.
See [binding and download contract](../migration/assignment-media-binding.md).

Previous increment: **Source-bound assignment media copy and byte verification**.
Signed v1 validation/v2 copy manifests bind complete selected submission key
positions to immutable imported assignment evidence and completed parent runs.
The CLI pins source object reads, validates bytes/type/size/hash, conditionally
writes private provenance-marked objects, and reads back actual destination bytes.
Retries verify matching staged objects rather than overwrite foreign lookalikes;
failures explicitly warn that private partial staging may remain. Reuses one DB
pool and short read-only authorization checks, never a DB transaction across S3 I/O.
Learner publication, historical file bindings, remaining media families, live AWS
acceptance and full-source rehearsal remain pending. MIG-003/MIG-004/MIG-005 stay
In Progress. See [manifest/operator contract](../migration/assignment-media-copy.md).

Previous increment: **Persist read-only assignment, submission and result history**
(PR #242, merged as `3be1b52`; exact-head CI passed).
Explicit signed v2 assent imports original definitions and results into separate
immutable Academy history tables, never live grades with invented authors,
grading instants or passing thresholds. The compiled CLI verifies completed
Identity/catalogue/paid-enrollment prerequisites, source chronology and current
authority; data, mappings and journal commit atomically. Private owner history
supports completed learners without reopening participation. Original file keys
are retained privately, not download links or proof of copied media bytes.
Remaining learning/media coverage and full-source rehearsals are still pending;
MIG-003/MIG-004 stay In Progress. See [operator/API contract](../migration/assignment-history-import.md).

Previous increment: **Native historical sessions, recordings and attendance**.
The signed source-to-target CLI now imports ended sessions through an Academy-owned
transaction port, exact immutable provenance receipts, completed prerequisite
checks and deterministic mappings. Missing V1 authors/durations require reviewed
evidence; locked or ambiguous media is held, not published. Completed learners
receive a separate private read-only history endpoint, never reopened participation.
External recording links are not proof of copied media bytes. Assignments, remaining
historical learning/media and the full rehearsal remain pending; MIG-003/MIG-004
stay In Progress. See [operator and API contract](../migration/learning-sessions-import.md).

V2 readiness is separate from retiring V1. Both may run side by side. V1 remains
authoritative for its existing cohort until an explicit ownership handoff; this work
does not enable bidirectional synchronization, duplicate billing/webhook processing,
or automatic cutover. Rehearsals use frozen snapshots and isolated targets. A fresh
snapshot/delta and reconciliation are required before any later authority handoff.

Previous increment: **Preserve pending week history before catalogue import**.
Archive v2 and catalogue v5 require separate signed preservation/deferral policies
and exact archive proof for week recording links, assignment instructions and due
dates. Older versions keep their original blockers. Native catalogue mappings can
then be created without stripping source fields or fabricating operational history.
The existing 180-day restricted retention policy is unchanged. Reports keep native
history obligations visible and never claim sessions, assignments or the complete
migration were imported. Native history adapters and full rehearsals remain next;
MIG-003/MIG-004 stay In Progress. See
[preservation contract](../migration/academy-history-preservation.md).

Previous increment: **Signed historical capstone and alumni source-to-target CLI**
(PR #238, merged as `2ee48bc`; exact-head CI passed).
Inspection, validation, explicit v2 apply, safe replay and read-only historical
target comparison now compose the Academy port with pinned source projections,
reviewed import/hold decisions, completed prerequisites, mappings and the journal.
Approval and publication remain separate; missing review attribution is held.
Compiled real PostgreSQL/V1-schema and public HTTP journeys cover late failure,
expiry, competing processes, source/target drift and later unpublication.
MIG-003/MIG-004 remain In Progress; actual source evidence and remaining learning
history/Content/media/rehearsal work are not claimed complete. See
[operator contract](../migration/capstone-history-cli.md).

Previous increment: **Historical capstone, graduation and alumni persistence adapter**
(PR #237, merged as `06579d9`; exact-head CI passed).
The Academy-owned transaction port inserts the surviving historical submission,
its evidenced review, graduation and optionally an explicitly published alumni
snapshot. It preserves the original valid public slug, refuses missing review
actors/invalid chronology and completes only the exact locked active enrollment.
No historical notifications are emitted. Real PostgreSQL and public HTTP journeys
verify the persistence path. The current increment above adds the operator path;
actual production records and missing evidence remain outside that verification.
MIG-003 and MIG-004 remain In Progress. See [adapter contract](../migration/academy-capstone-history-import.md).

Previous increment: **Publish explicit full-reconciliation blockers**
(PR #236, merged as `bde2b3d`; all CI passed).
The existing financial target report now distinguishes fixed scope limitations,
held financial decisions, source coverage gaps and target discrepancies in a
deterministic aggregate-only blocker list. Failed/incomplete reports retain only
an incomplete-assessment marker. This explains why matching one imported subset
is not full reconciliation, without certifying evidence from other commands or
changing any completion flag. MIG-004 stays In Progress. See
[blocker/operator contract](../migration/financial-reconciliation-blockers.md) and
[verification evidence](../migration/evidence/mig-004-reconciliation-blockers.md).

Previous increment: **Reject reviews expiring during pending-application reconciliation**
(PR #235, merged as `3fc99f9`; all CI passed).
The pending-application target report now rechecks its signed migration review
and context after inspection, before setting final target comparison/status.
A real signed-review/compiled-CLI regression imports an unpaid application and
draft, preserves a paid hold, then waits across review expiry under a PostgreSQL
lock. Old code reported success; the fix must return blocked/nonzero with
unchanged source/target/side-effect fingerprints. This is not a student admission
approval or a change to application retention. MIG-004 stays In Progress. See
[operator contract](../migration/financial-target-reconciliation.md) and
[verification evidence](../migration/evidence/mig-004-pending-reconciliation-expiry.md).

Previous increment: **Reject approvals expiring during target reconciliation**
(PR #234, merged as `25e17c6`; all CI passed).
The financial target report revalidates the full signed approval chain and
command context after database inspection, before publishing final target
coverage flags. A real signed-approval/compiled-CLI regression holds target
inspection across approval expiry and requires a blocked nonzero result with
unchanged source/target fingerprints. This regression reproduced success on the
old code and fails closed after the fix. MIG-004 stays In Progress. See
[operator contract](../migration/financial-target-reconciliation.md) and
[verification evidence](../migration/evidence/mig-004-reconciliation-expiry.md).

Previous increment: **Reconcile reviewed fee and net amounts**
(PR #233, merged as `98dc962`; all CI passed).
The existing read-only target report now partitions selected evidence fees and
gross-minus-fee amounts into plan-held, student-write-held and proposed buckets.
It totals only exact-matching target graphs and reports separate source fee
completeness and proposed-target fee coverage controls. Unknown fees are not
zero, aliases are not counted twice, and unresolved duplicate holds prevent
complete source fee coverage. No bank-settlement or external-authenticity claim
is made. MIG-004 stays In Progress. See [operator contract](../migration/financial-target-reconciliation.md)
and [verification evidence](../migration/evidence/mig-004-fee-net-reconciliation.md).

Previous increment: **Verify original financial evidence bytes**
(PR #232, merged as `e069026`; all CI passed).
The read-only operator command now verifies a private local bundle against the
payment and fee hashes in signed version-4 evidence. It checks actual original
bytes, deduplicates shared artifacts and repeats current source/authority
validation. Finance still owns verifying external origin and record meaning;
MIG-004 stays In Progress. See [operator contract](../migration/financial-artifact-integrity.md)
and [verification evidence](../migration/evidence/mig-004-financial-artifact-integrity.md).

Previous increment: **Use one source snapshot for financial and enrollment reconciliation**
(PR #231, merged as `e73f9de`; all CI passed).
Both source extractors now share one read-only repeatable-read transaction.
A controlled concurrent source change verifies that the real operator command
compares one point in time rather than mixing financial and enrollment views
from separate transactions. Source changes visible before the snapshot remain
blocked by the signed hashes. MIG-004 stays In Progress. See
[operator contract](../migration/financial-target-reconciliation.md) and
[verification evidence](../migration/evidence/mig-004-shared-reconciliation-snapshot.md).

Previous increment: **Reconcile linked paid Academy and Billing graphs**
(PR #230, merged as `762c5c9`; all CI passed).
The financial target report now also inspects the imported application, profile,
enrollment and settlement proof for full-payment and installment imports in the
same read-only target transaction. Combined target success requires both domains
to match; Academy drift remains visible even when Billing amounts still match.
MIG-004 remains In Progress pending full financial evidence and reconciliation.
See [operator contract](../migration/financial-target-reconciliation.md) and
[verification evidence](../migration/evidence/mig-004-academy-financial-target-graphs.md).

Previous increment: **Report pending-application target coverage by source table**
(PR #229, merged as `06f8d76`; backend, migrations and integration CI passed).
The read-only reconciliation now partitions `cohort_applications` and
`waitlist` separately into imported and held decisions. This allows operators
to compare each population with the financial source report without conflating
the two tables; it does not claim both reports share one atomic source snapshot.
MIG-004 remains In Progress; full financial coverage and external evidence
authenticity remain unverified. See [operator contract](../migration/financial-target-reconciliation.md)
and [verification evidence](../migration/evidence/mig-004-pending-application-target-reconciliation.md).

Previous increment: **Reject extraneous mappings in financial target runs**
(PR #228, merged as `74105de`). The read-only financial target report counts
all identifier mappings created by its completed run and requires the count to
match mappings derived from the signed projections, in addition to matching
each expected graph.

Previous increment: **Reconcile signed pending applications against target**
(PR #227, merged). It binds the signed source snapshot to the completed
pending-application journal, exact application/profile mappings and target
graphs, including rejection of extra mappings from that run. Held decisions
remain excluded. See [verification evidence](../migration/evidence/mig-004-pending-application-target-reconciliation.md).

Previous increment: **Expose application and waitlist financial source coverage**
(PR #225, merged). The financial target report now reports paid versus pending
application counts and validates payment-reference/payer links, plus waitlist
totals, deposit flags, and waitlist payment-row counts. These are source-side
financial checks only. See [verification evidence](../migration/evidence/mig-004-application-waitlist-coverage.md).

Previous increment: **Reconcile source obligations with V2 Billing amounts**
(PR #223, merged as `4a0cdc8`). Every reviewed `student_billing.total_due` is
partitioned into tuition-held, student-write-held, and proposed amounts, with
proposed obligations compared to exact-matching same-run V2 Billing graphs. See
[verification evidence](../migration/evidence/mig-004-obligation-coverage.md).

Previous increment: **Reconcile payment-ledger amount coverage** (PR #221,
merged as `5448754`). It added overflow-checked integer-kobo rollups for student
and waitlist payment ledgers, alias-adjusted economic totals, held/proposed
buckets, and exact-matching target transactions. See [verification evidence](../migration/evidence/mig-004-financial-amount-reconciliation.md).

Previous increment: **Account for all payment-ledger rows in target reconciliation**
(PR #220, merged as `cf60785`). The report categorizes every source payment row
as a same-payment alias, duplicate hold, financial-plan hold, student-write
hold, or proposed import, and confirms proposed-row counts match the compared
target graph scope. It retains aggregate-only output and false full-reconciliation
flags. See [operator contract](../migration/financial-target-reconciliation.md)
and [verification evidence](../migration/evidence/mig-004-financial-payment-coverage.md).

Previous increment: **Bind reviewed source payment artifacts to the pinned snapshot**
(PR #219, merged as `df71354`). Evidence document version 4 binds original
payment and fee artifact digests/locators; plan version 5 consumes it. No provider
export is fetched, no Paystack API is called, and external authenticity remains
unverified. See [operator contract](../migration/financial-evidence-review.md#version-4-original-evidence-artifact-bindings),
[duplicate-reference composition](../migration/financial-reference-composition.md),
and [verification evidence](../migration/evidence/mig-004-financial-artifact-binding.md).

Previous increment: **Read-only Billing target reconciliation** (PR #215,
merged). Its operator command verifies the signed Academy apply approval and
write intent, exact snapshots, completed immutable import journal, required
legacy-ID mappings and native Billing payment graphs. It reports aggregate
match/missing/conflict counts for payments, transactions, allocations, receipts
and installment records. External provider authenticity, unselected/held source
records, full financial reconciliation and cutover remain outstanding. See
[operator contract](../migration/financial-target-reconciliation.md) and
[verification evidence](../migration/evidence/mig-004-financial-target-reconciliation.md).

Previous increment: **Reviewed application-only Identity provisioning** (PR #214, merged).
The separate signed stage creates pending, unverified, passwordless Identity
accounts for explicitly reviewed application-only groups, with canonical and
alias mappings. It requires both unassigned Identity import permissions and
clean schema53. It sends no messages and grants no roles/access. The pending
application writer can now consume completed applicant Identity provenance;
paid deposits, ambiguous groups, remaining adapters, reconciliation, rehearsals
and cutover remain pending. MIG-003/MIG-004 stay In Progress. See
[applicant Identity contract](../migration/academy-applicant-identities.md) and
[verification evidence](../migration/evidence/mig-003-applicant-identities.md).

Previous increment: **Reviewed unpaid application/profile rehearsal writer**.
PR #213 is merged. Its separate signed atomic stage imports expired submitted
forms and unchanged unpaid waitlist drafts only for explicitly resolved,
imported Identity subjects. It requires reviewed catalogue routing, fresh
source/authority/provenance and the unassigned migration52 permission. No
accounts, roles, billing, seats, enrollments or messages are created. See
[contract](../migration/pending-applications.md).

Previous increment: **Separately approved imported student access and onboarding policy** (PR #212, merged).
PR #211 is merged. The stage added a separate signature/permission and
atomic student-role journal for already imported paid graphs, explicit holds,
active/email-verified eligibility, password-setup classification and replay
that preserves later revocation/suspension. Rehearsal delivery stays silent.
The new reversible permission migration51 is unassigned; fresh graph/access
approvals pin schema51. Pending applications, remaining adapters, full
reconciliation and post-cutover delivery remain pending. MIG-003/MIG-004 stay
In Progress. See [student-access contract](../migration/student-access.md).

Previous increment: **Atomic Academy/Billing rehearsal writer** (PR #211, merged).
PR #207 is merged. The explicit apply command composes full-payment and initial
installment native writers with fresh source/authority/provenance/tuition/capacity
checks, actual receipt reissue timing, stable mappings and immutable journal in
one transaction. Exact replay rejects drift and never resets later edits. Local
checks, full real integration and repeated actual-V1 SQL CLI verification pass
on schema 50. Publication/final-head CI are tracked in issue #71. No roles, pending applications, notifications,
full reconciliation or cutover are claimed. MIG-003/MIG-004 stay In Progress.
See [operator contract](../migration/academy-atomic-apply.md).
See [verification evidence](../migration/evidence/mig-003-academy-atomic-apply.md).

Previous increment: **Explicit signed Academy apply approval and permission** (PR #207, merged).
PR #206 is merged. A separately signed scope binds exact proposal bytes and
transformation policy. Migration 44 adds dedicated apply permission with no
automatic grants; its aggregate-only validator rechecks native projection and
current permission read-only. Old reviews/proposals are never promoted to write
authority. Target pin advances to clean schema 44; no main local migration or V1
edits. Actual writer/journal/replay, roles and reconciliation remain pending;
MIG-003/MIG-004 stay In Progress. See [contract](../migration/academy-apply-approval.md).

Previous increment: **Read-only native Academy enrollment projection** (PR #206, merged).
PR #205 is merged. Version-2 lifecycle/profile evidence produces stable native
Academy candidates bound to Billing's exact full/initial payment threshold.
Manual suspension/disqualification remains independent of current installment
payment locks. The new aggregate-only preview is read-only, preserving holds;
no roles, journal/replay, schema/HTTP changes or actual import are enabled.
Authorized apply, provenance and reconciliation remain pending; MIG-003/MIG-004
stay In Progress. See [Projection contract](../migration/academy-projection.md).

Previous increment: **Signed Academy lifecycle/profile review** (PR #205, merged).
PR #204 is merged. Version-2 enrollment reviews explicitly bind the mapped cohort,
historical application/profile and enrollment lifecycle evidence. Native Academy
validation rejects inconsistent chronology; unresolved history remains held.
Version 1 remains destination-only. This is read-only and does not independently
prove payment, create Academy records or grant roles. Schema stays 43.
Actual Academy projection must bind payment confirmation to Billing's exact
threshold instant. Authorized apply, mappings/journal/replay, roles and
reconciliation remain pending; MIG-003/MIG-004 stay In Progress.
See [Lifecycle contract](../migration/academy-lifecycle-review.md).

Previous increment: **Read-only native Billing projection** (PR #204, merged).
PR #203 is merged. Reviewed version-2 fee evidence and separately signed proposal
intent are transformed to validated native Billing payment/receipt/installment
candidates with stable typed IDs. The preview CLI is aggregate-only and read-only;
reserved application identities do not create Academy records. Schema stays 43.
Academy lifecycle transformation, authorized apply, mappings/journal/replay, roles
and reconciliation remain pending; MIG-003/MIG-004 stay In Progress.
See [Projection contract](../migration/financial-projection.md).

Previous increment: **Explicit historical payment-fee evidence** (PR #203, merged).
PR #202 is merged. Version-2 signed payment/evidence review requires an explicit
integer fee and restricted audit reference for every collection, including
manual/zero fees. Version 1 remains read-only with unknown fees; gross student
allocations are not reduced and missing fees are never defaulted to zero.
Schema stays 43; no apply/roles/journal/replay is enabled. MIG-003/MIG-004 remain
In Progress. See [Fee contract](../migration/financial-fee-evidence.md).

Previous increment: **Separately signed financial write-proposal intent boundary** (PR #202, merged).
PR #201 is merged. A new independently signed scope binds exact enrollment and
version-3 financial reviews, explicit per-student proposals/holds and proposal
digests. Its CLI rechecks existing prerequisites read-only; existing signatures
are not silently promoted to write authority. Schema stays 43 and no apply,
roles, mappings/journal/replay or source transformation is enabled.
MIG-003/MIG-004 remain In Progress. See [Intent contract](../migration/financial-write-intent.md).

Previous increment: **Historical Academy installment enrollment persistence building block** (PR #201, merged).
PR #200 is merged. Migration 43 records immutable Academy installment/current-lock
provenance. Internal Identity/Billing/Academy composition inserts confirmed
installment enrollments atomically with current capacity guards and rollback;
genuine later live payments release imported locks without rewriting initial
proof. No signed operator apply or role/access grant is enabled. Rehearsal targets
require clean 43 exactly; MIG-003/MIG-004 remain In Progress.
See [Persistence contract](../migration/academy-installment-persistence.md).

Previous increment: **Historical Academy installment relationship validation boundary** (PR #200, merged).
PR #199 is merged. Academy-owned candidate validation and orchestration bind
confirmed enrollment to the real initial-payment threshold, with explicit current
locks for unpaid overdue rows and independent manual suspension. This is a pure
validation boundary, not an Academy writer or signed operator import. Schema
remains 42. Academy provenance/persistence and atomic composition remain next;
MIG-003/MIG-004 stay In Progress. See [Relationship contract](../migration/academy-installment-relationship.md).

Previous increment: **Historical Billing installment persistence building block** (PR #199, merged).
PR #198 is merged. Migration 42 records immutable installment snapshot provenance,
distinguishing historical activation from real live payment events. Internal
INSERT-only persistence preserves explicit uneven schedules and ledger-derived
activation/payment/overdue state. No signed operator apply, Academy lock import or
access grant is enabled. Those remain next dependencies; MIG-003/MIG-004 stay
In Progress. See [Installment persistence](../migration/billing-installment-persistence.md).

Previous increment: **Historical Academy/full-payment persistence building block** (PR #198, merged).
PR #188 is merged; tracked migration 41 adds immutable historical settlement
provenance without inventing live reservations or Billing events. Domain-owned
Academy and Billing writers compose in one transaction for full-paid relationships,
with imported Identity eligibility, exact inspection, bounded locking and rollback.
This is an internal adapter, NOT a signed operator apply workflow. Mapping/journal
composition, write-scope approval, installments/locks, role policy and target
financial reconciliation remain pending; MIG-003/MIG-004 stay In Progress.
See [Enrollment persistence contract](../migration/academy-enrollment-persistence.md).

Previous increment: **Domain-owned Billing persistence building block** (PR #197, merged).
The insert-only transactional adapter persists a fully materialized obligation,
successful transactions, whole allocations and receipts, validates ledger-derived
state and supports exact target-content inspection without adopting live records.
The caller must provide signed write authority, Academy linkage, mappings and
immutable migration provenance in the same transaction; that orchestrator wiring
and installment/lock persistence remain pending. No operator apply mode is enabled.
Source reconciliation (PR #191), payment-evidence review (PR #192) and historical
tuition review (PR #193), obligation/allocation review (PR #194), installment/lock review (PR #195) and receipt/reissue review (PR #196) are merged.
External authenticity review, receipt evidence, persistence and V2 comparisons remain required before full financial
reconciliation or enrollment persistence. MIG-003 remains In Progress while its
financial prerequisite is implemented.
See [Financial source reconciliation](../migration/financial-source-reconciliation.md).
See [Signed financial evidence review](../migration/financial-evidence-review.md).
See [Signed historical tuition review](../migration/financial-tuition-review.md).
See [Signed financial plan review](../migration/financial-plan-review.md).
See [Historical installment and lock review](../migration/financial-installment-review.md).
See [Historical receipt/reissue review](../migration/financial-receipt-review.md).
See [Billing persistence building block](../migration/billing-persistence-adapter.md).
The signed enrollment destination review is merged (PR #189), following source
inspection (PR #187). It validates person/course/status candidates and explicit
holds without creating operational records or certifying financial evidence.
See [Signed enrollment review](../migration/academy-enrollment-review.md).
See [Academy enrollment source inspection](../migration/academy-enrollment-inspection.md).
The assignment source inspection increment is merged (PR #183).
Read-only inventory identifies synthesized definition candidates, submission
relationships and unresolved grading/media/schedule review without target writes.
See [Assignment inspection](../migration/academy-assignment-inspection.md).
The catalogue archive-proof increment is merged (PR #182).
Separately signed version-4 apply reviews bind an exact encrypted archive to the
reviewed catalogue source and compare every preserved routing/transcript value.
Existing version-3 signatures and session/assignment blockers remain unchanged.
The restricted archive increment is merged (PR #181).
The user approved encrypted migration-administrator-only archives with a fixed
180-day retention period. Local export, verification and expired-file cleanup
preserve routing/transcript values without operational imports. Production
storage/scheduling remain separate rollout work.
See [Restricted Academy archives](../migration/academy-restricted-archive.md).
The preceding **Atomic Academy catalogue persistence** increment is merged (PR #180).
Separately signed version-3 reviews consume matching durable approval and import
cohorts, courses, assignments and approved curriculum atomically with mappings
and a replay-safe journal. Unsupported archive/session/assignment obligations
block writes; this is not full Academy migration completion.
See [Academy catalogue import](../migration/academy-catalogue-import.md).
The preceding **Durable migration-time Academy approval evidence** increment is merged.
Version-2 signed reviews and a separate write permission record immutable
approval evidence with exact replay, without importing catalogue or assignments.
See [Academy approval records](../migration/academy-approval-records.md).
The preceding read-only signed curriculum review is merged.
The user-approved policy records new migration-time decisions rather than
inventing V1 approval/assignment history. Read-only signed validation requires
explicit administrator assent and current instructor eligibility; it creates
no approval records, assignments or access grants.
See [Academy curriculum review](../migration/academy-curriculum-review.md).
The curriculum source-inspection increment is merged.
See [Academy curriculum inspection](../migration/academy-curriculum-inspection.md).
Signed Academy catalogue preflight is merged. It validates reviewed schedules,
capacity, pricing/payment terms and imported owner references without writes.
Instructor-assignment recording and catalogue persistence are merged.
See [Academy catalogue review](../migration/academy-catalogue-review.md).
The preceding cohort source-readiness inspection is also merged.
See [Academy cohort inspection](../migration/academy-cohort-inspection.md).
The Workforce roster import increment is merged:
Signed version-2 rosters import staff relationships and business arms with
immutable receipts and an atomic journal; old version-1 reviews remain read-only.
No invitations, lifecycle events, or product grants are emitted by the import.
See [Workforce roster import](../migration/workforce-roster-import.md).
Contacts, Identity users/selected credentials and approved administrator/instructor
assignments have scoped rehearsal adapters. The signed readiness audit reports
current account-state counts without changing accounts or proving login/access.
See [Identity readiness audit](../migration/identity-readiness.md).
Identity email delivery remains disabled
until the frontend action pages and verified sender are configured; real Resend
delivery/inbox verification and any reviewed bulk migration dispatch remain pending.
See [Identity email delivery and frontend handoff](../migration/identity-email-delivery.md).
The reviewed real Workforce roster rehearsal, enrollment-derived student roles,
Academy, Billing, Content, archive, and media work remain part of MIG-003;
isolated stage success is not a completed migration.

Next dependency work: complete **MIG-004** financial evidence/target comparisons,
then continue **MIG-003** application/enrollment and Billing persistence.

## Priority 2 application increments — 2026-10-10

| ID | Task | Status |
|---|---|---|
| ADM-NOT-001 | Personal permission-scoped operational inbox and read state | DONE |
| ADM-NOT-002 | Durable worker delivery and retry/ownership acceptance | DONE |
| ADM-NOT-003 | Admin inbox filters, states and shared unread badge | DONE |

See [Priority 2 acceptance](priority-2.md). Canonical migration/V1 target pin is
49; older apply approvals require renewed review/signatures. These increments
do not complete production provider or V1 migration rehearsal acceptance.

## Priority 3 — Remaining product scope

Completed product increments: **P3-001 — Personal profile editing** and
**P3-002 — Graduation certificates and verification**, and
**P3-003 — Permission, responsive and error-state coverage**. These have API/UI delivery
and acceptance recorded in the Priority 3 tracker. The canonical schema and V1
apply target remain 50; certificates read existing graduation snapshots.

Next: **P3-004 — The separate public website**.

See [Priority 3 delivery tracker](priority-3.md). V1 migration rehearsal and
Priority 2 live-provider acceptance remain separate outstanding tracks.
