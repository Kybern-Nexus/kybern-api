# Database Migrations

Migrations are applied only by the dedicated `cmd/migrate` process. The API and
worker must never run migrations automatically during startup.

Migration 44 adds `academy.legacy_enrollment.apply` with no automatic role grants.
Rollback removes the key and its explicit role assignments; re-up does not
restore assignments. The reviewed rehearsal tools require clean schema 44.
See [signed apply-approval boundary](../docs/migration/academy-apply-approval.md).

The SQL files are embedded into the executable at build time, so the deployed
binary and its migrations are one immutable artifact. Run `cmd/migrate up` for
all pending migrations, `cmd/migrate up N` for a bounded rollout,
`cmd/migrate version` to inspect state, or `cmd/migrate down N` for an explicit
bounded rollback.

Rules:

- Migrations are immutable after production use.
- Every migration has matching up and down files.
- PostgreSQL migrations use explicit transactions when their statements permit.
- Each domain owns changes inside its schema.
- Destructive changes require an expand-and-contract rollout.
- CI must apply all up migrations to an empty database.
- Migration rehearsals must also run against production-shaped V1 snapshots.

## Tracked migrations

- `000001_platform_schemas` creates the seven domain schemas and the shared
  transactional outbox table.
- `000002_identity_models` creates the Identity persistence model in `auth`:
  users, credentials, roles, permissions, role grants, session families,
  sessions, and one-time secrets.
- `000003_identity_invitations` binds an invitation-purpose secret to its exact
  privileged role and inviter.
- `000004_identity_recovery` binds password-reset secrets to the active
  credential version and email-verification secrets to the exact normalized
  address. It also enforces at most one active secret per user and purpose.
- `000005_academy_models` creates cohorts, per-cohort courses and instructor
  assignments, curriculum versions and immutable review decisions,
  course-scoped applications, and enrollments in `academy`.
- `000006_academy_application_uniqueness` prevents concurrent duplicate
  applications by the same Identity user for the same cohort-owned course.
- `000007_academy_self_service_enrollment` replaces manual application review
  with payment-pending applications, private application profiles, expiring
  capacity reservations, and idempotent Billing-confirmed enrollment creation.
- `000008_billing_models` creates provider-neutral payment obligations,
  collection transactions, immutable receipts, and allocation ledger entries
  in `billing`.
- `000009_paystack_initialization` adds adapter-owned resumable checkout state
  linked to pending Billing transactions, with one active checkout per payment
  and immutable provider response fields.
- `000010_paystack_webhooks` adds immutable, digest-only Paystack webhook
  receipts used to make successful-charge processing database-idempotent.
- `000011_identity_student_role` installs the fixed `academy.student` system
  role required by paid-enrollment Identity provisioning.
- `000012_academy_course_tuition` adds the server-owned NGN minor-unit price
  used when Billing initializes an enrollment checkout.
- `000013_identity_applicant_sessions` adds short-lived, email-verified,
  application-only browser sessions and returning access links for prospective
  learners without passwords.
- `000014_identity_password_setup` adds a dedicated one-time first-password
  setup binding for paid learners who did not previously own a credential.
- `000015_academy_curriculum_content` adds ordered curriculum weeks and
  materials, prevents content mutation outside editable version states, and
  requires at least one week before review or approval.
- `000016_academy_class_sessions` adds course-scoped session windows,
  immutable reschedule history, ordered recordings, and cancellation state.
- `000017_academy_attendance` adds exact-session/enrollment attendance evidence,
  immutable first joins, bounded repeat joins, and join-window enforcement.
- `000018_academy_assignments` adds exact-course coursework, immutable learner
  revisions, bounded file metadata, and immutable grading history.
- `000019_academy_break_it_labs` adds published challenge windows, immutable
  submissions and reviews, and accepted-submission winner selection.
- `000020_academy_discussions` adds exact-course threads, replies, revisions,
  mentions, reactions, media metadata, and endorsements.
- `000021_academy_notifications` adds a durable, preference-aware in-app inbox
  projected idempotently from Academy outbox events.
- `000022_academy_installment_billing` adds course installment terms,
  immutable application plan selection, Billing installment schedules and
  manual-payment audit records, and retained Academy payment-lock history.
- `000023_academy_disciplinary_workflows` adds immutable, enrollment-scoped
  disciplinary action and payment-lock history.
- `000024_academy_capstones_graduation_alumni` adds immutable capstone,
  graduation, and curated alumni publication state.
- `000025_academy_reporting_projections` adds indexes supporting bounded,
  Academy-owned administration projections.
- `000026_content_profile_projects` adds the singleton public profile,
  normalized ordered sections, durable project publication state, and the
  unassigned `content.manage` permission catalogue entry.
- `000027_content_blog_engagement` registers frontend-owned blog posts and adds
  privacy-preserving views, likes, threaded comments, revisions, and moderation.
- `000028_consulting_leads` adds immutable, idempotent public consulting lead
  capture and atomic lead-created events.
- `000029_consulting_lead_administration` adds permission-checked lead
  lifecycle, ownership, immutable notes/history, and terminal disposition
  metadata without changing immutable intake.
- `000030_consulting_lead_assignee_list_index` aligns the assignee index with
  the stable newest-first administration list order.
- `000031_workforce_models` creates Workforce members and independent,
  time-bounded Kybern business-arm memberships with protected history.

The Identity migration stores password hashes as protected text and opaque
session, CSRF, and one-time-secret digests as fixed 32-byte `BYTEA` values. Its
foreign keys prevent sessions from crossing user, credential, or rotation-family
boundaries. Partial unique indexes prevent multiple active password credentials
or unrevoked copies of the same role assignment. Check constraints enforce the
domain states, terminal metadata, and timestamp ordering documented in
[`identity-models.md`](../docs/architecture/identity-models.md).

Rolling back `000002` removes only Identity tables and leaves the `auth` schema
owned by `000001`. Rolling back `000001` then removes the empty domain schemas.

The Academy migration preserves the `Cohort -> Course -> Application ->
Enrollment` hierarchy with composite foreign keys. Deferred constraints allow a
course and its required active lead assignment to be created or replaced in one
transaction, and allow a curriculum review and its version state transition to
commit atomically. Database triggers reject invalid curriculum cloning,
self-review, publication without approval, mutation of historical review rows,
and enrollment from a non-payment-confirmed application. Stable user UUIDs are stored as
cross-module references without foreign keys from `academy` to `auth`.

Rolling back `000005` removes only the Academy tables, triggers, and functions;
the `academy` schema remains owned by `000001`, and Identity and platform data
are unchanged.

Rolling back `000006` removes only the course/applicant uniqueness constraint;
it preserves all Academy rows and the rest of the Academy schema.

Rolling back `000007` removes profiles and reservations and maps application
states back to the pre-correction representation. Because the old model
required a human decision actor, the rollback creates a synthetic UUID for
payment-confirmed and expired rows; no Identity foreign key is introduced.
Drafts map to the old submitted state, while abandoned drafts map to withdrawn
using their abandonment time so the older non-null timeline remains valid.
Partial indexes bound the scheduled draft-inactivity and abandoned-retention
scans without penalizing payment or enrollment queries.

The Billing migration stores all amounts as signed 64-bit minor units and
currently accepts only NGN/kobo. Internal composite foreign keys keep receipts
and allocations attached to the correct payment, transaction, and currency,
while Identity user IDs and Academy application IDs remain cross-module
references without database foreign keys. Deferred constraint triggers lock the
affected payment and transaction rows and require allocation ledger totals to
match the payment snapshot at commit. Receipts and allocations are immutable,
successful provider transaction identifiers are unique per provider, and
terminal transaction/payment state cannot be rewritten.

Rolling back `000008` removes only the Billing tables, triggers, and functions;
the `billing` schema remains owned by `000001`, and Academy, Identity, and
platform data are unchanged.

Migration `000009` stores only the Paystack authorization URL and access code
needed to resume checkout. It stores neither the backend secret nor customer
email. A composite foreign key binds each session to the exact transaction,
payment, and provider; lifecycle triggers permit only an active-to-consumed or
active-to-invalidated transition and preserve terminal history. The unique
active-payment index makes checkout reuse database-backed under concurrency.

Rolling back `000009` removes checkout-session adapter state and its supporting
transaction identity constraint. The four provider-neutral Billing tables and
all earlier module data remain intact.

Migration `000010` stores the provider event type, opaque provider transaction
ID, owning local transaction, SHA-256 payload digest, and processing times. It
does not store the raw webhook body, signature, customer object, email, IP
address, or payment-instrument data. A unique provider/event/transaction key
and immutable-row trigger make retry deduplication durable.

Rolling back `000010` removes only webhook idempotency receipts. Settled
transactions, financial receipts, allocations, payments, and earlier adapter
state remain intact.

Migration `000011` tracks the required student authorization catalogue entry
instead of relying on a manual database seed. The fixed role contains no user
data or permissions; course access remains an Academy enrollment decision.
Rolling it back deletes only that exact system role. PostgreSQL intentionally
rejects the rollback while student assignments still reference it, preventing
silent privilege-history loss.

Migration `000012` adds a non-negative tuition amount to each course. Existing
pre-contract rows and non-HTTP maintenance inserts default safely to zero, while the HTTP administration
boundary requires a positive value for every newly created course and the
checkout boundary refuses zero-priced legacy rows. Rolling it back removes only
that price column and its constraint.

Migration `000013` stores only SHA-256 digests of independent applicant-session,
CSRF, and returning access-link secrets. Sessions are limited to the application
HTTP boundary, expire after 24 hours, and require an active email-verified
Identity user. Returning links are single-use, independently expiring, and
replace any earlier unconsumed link. Neither mechanism can authenticate
administrator, instructor, or general account routes. Rolling the migration
back removes only these scoped sessions and access links.

Migration `000014` keeps first-password setup separate from password recovery:
only an active, email-verified user without an active password credential is
eligible. The raw setup token is delivered once and only its SHA-256 digest is
stored. A binding table locks the token to the exact user and normalized email,
while the existing one-active-secret constraint supersedes older setup links.
Completing setup atomically consumes the token and creates the first Argon2id
credential. Rolling the migration back removes setup bindings and any remaining
setup-purpose secrets before restoring the earlier purpose constraint; existing
credentials created through a completed setup are intentionally preserved.

Migration `000015` stores each version's ordered weeks and bounded material
metadata as normalized Academy rows rather than an untracked JSON blob. Database
triggers keep submitted and approved snapshots immutable and reject an empty
submission even if a caller bypasses the service. Rolling it back removes only
the curriculum-content tables and their two enforcement functions; curriculum
version and review history remains owned by `000005`.

Migration `000016` adds course-delivery class sessions tied to the course's
exact published curriculum version and week. Deferred scope enforcement keeps
each bounded UTC session window inside its cohort. Reschedules append immutable
old/new schedule records instead of overwriting audit history, recordings are
independent ordered immutable HTTPS records, and cancellation preserves the
session identity needed by later attendance work. Rolling it back removes only
the three session tables and their enforcement functions, then removes the
composite curriculum-week key introduced for exact version binding; curriculum
content and all earlier Academy state remain intact.

Migration `000017` adds one attendance record per class-session/enrollment pair.
Composite foreign keys bind the record to the session and enrollment's exact
course and learner. Deferred scope enforcement requires an active enrollment
and a join between 15 minutes before start and the session end; updates preserve
the immutable first join, may only advance the latest join, and deletion is
blocked. A session with attendance evidence can no longer be rescheduled.
Rolling it back
removes attendance storage and its enforcement functions, then removes only the
composite enrollment key introduced for exact ownership.

Migration `000018` adds assignment definitions tied to the exact published
course, curriculum version, and week; one logical submission per assignment
and enrollment; immutable submission revisions and ordered file metadata; and
immutable grade revisions. Deferred triggers enforce active enrollment,
assignment windows, repository/file policy, and current-revision/current-grade
consistency. Scores determine pass/fail at the database boundary, resubmission
cannot replace passed work, assignment definitions cannot change after opening
or submission, and all history deletion is blocked. File object keys are
learner-prefixed opaque metadata; actual media transfer and signed access remain
the Platform media adapter's responsibility. Rolling the migration back removes
only assignment storage and its enforcement functions.

Migration `000019` adds course-scoped Break-It Labs with draft publication,
bounded challenge windows, one logical learner submission with immutable
revisions, immutable review decisions, and post-close winner awards. Deferred
constraints revalidate exact-course active enrollment, the open submission
window, current revision/review state, and accepted-work winner eligibility.
Published challenge content and all submission, review, and winner history are
protected from destructive mutation. Public projections can therefore expose
only closed labs and explicitly selected winner solutions without leaking
active or non-winning work.

Migration `000020` adds exact-course discussion threads and replies with
append-only revisions, bounded media metadata, validated explicit mentions,
idempotent closed-set reactions, and one immutable reply endorsement. Database
triggers enforce current-revision pointers, exact-course participant mentions,
author-owned opaque media keys, legal state transitions, reaction/entity
scope, and non-destructive history. Active learners can write while completed
learners remain read-only through the application boundary; administrators and
actively assigned instructors moderate through separate permission checks.
Rolling it back removes only discussion storage, triggers, and functions while
preserving courses, enrollments, Identity data, and all earlier Academy state.

Migration `000021` stores only closed notification kinds and typed subject
identifiers; clients derive presentation and navigation without trusting
database-authored text or URLs. PostgreSQL is authoritative for history,
one-way read state, versioned channel preferences, replay idempotency, and
expiry. In-app categories default on and future email intent defaults off.
Rolling it back removes only notification rows, preferences, indexes, triggers,
and enforcement functions.

Migration `000022` keeps the full financial obligation in Billing and adds a
bounded installment schedule whose minor-unit amounts sum exactly to tuition.
Course terms and the applicant's pre-submission selection remain in Academy.
Manual-payment records are immutable and identify the recorder, source,
external idempotency reference, effective receipt time, and system record time.
The migration installs the `billing.payment.record` permission catalogue entry
without granting it to a role, preserving least-privilege deployment bootstrap.
The enrollment stores only a deferrable pointer to its one current payment lock;
released lock rows remain historical. Deferred triggers require that pointer to
match an unreleased lock, while a partial unique index prevents concurrent
active locks. Rolling the migration back removes these records, triggers, and
columns and restores the earlier application/course representation without
touching the core Billing ledger or unrelated Academy data.

Migration `000026` stores the public profile as one root plus normalized,
ordered experience, education, certification, and skill rows. Projects retain
stable UUIDs and slugs across draft, published, and unpublished states;
PostgreSQL rejects project deletion and indexes the public ordering projection.
Audit user UUIDs are cross-module references without Identity foreign keys.
Rolling it back removes only these Content tables, their delete guard, and the
exact unassigned `content.manage` permission row; PostgreSQL intentionally
refuses that rollback while a role grant still references the permission so
authorization history cannot be silently discarded. All earlier domain data
and the `content` schema remain intact.

Migration `000027` registers frontend-owned MDX posts and stores their views,
likes, comment threads, immutable comment revisions, immutable moderation
decisions, and visitor receipts in Content. A visitor is represented only by a
32-byte SHA-256 digest. Composite deferrable foreign keys keep parent/root and
current/public revision pointers within the same post or comment; depth checks
bound replies to three levels. Unique receipt keys make post and comment likes
idempotent, while the viewer row retains the last UTC date counted. Revision
and moderation triggers reject update or delete, and post/comment relationships
prevent destructive history removal. The migration installs but does not grant
`content.comment.moderate`; rollback removes only CNT-002 tables, triggers,
function, indexes, and that exact unassigned permission.

Migration `000028` adds durable Consulting lead intake with normalized email,
bounded private contact fields, a unique SHA-256 submission digest, and a
payload fingerprint that rejects idempotency-key reuse with different input.
An immutable-intake trigger blocks edits to submitted fields and hard deletes
while leaving lifecycle columns available for CON-002. Status/submission and
email/time indexes support administration and repeat-contact review without
making email unique. Rolling back removes only the Consulting lead table,
indexes, trigger, and protection function; the `consulting` schema and shared
outbox remain intact.

Migration `000029` installs the unassigned `consulting.lead.manage` permission,
expands the lead lifecycle, adds current assignment and terminal closure fields,
and stores append-only status, assignment, and note records. User UUIDs are
cross-module references without Identity foreign keys. Lifecycle and assignment
checks constrain internally consistent state while the existing intake trigger
continues to reject PII edits and hard deletes. Rolling back removes only the
administration records and permission, maps leads back to the original `new`
state, and preserves every CON-001 intake row. PostgreSQL refuses permission
removal while an authorization grant still references it, preventing silent
loss of authorization history.

Migration `000030` replaces the initial assignee/activity index with an index
whose assignee, submission-time, and UUID ordering matches the bounded
newest-first lead list. Its rollback restores the exact migration-29 index and
does not touch lead or activity data.

Migration `000031` creates the independently owned `workforce` schema. Members
reference stable Identity user UUIDs without a cross-schema foreign key or
duplicated Identity profile data. A partial unique index permits only one
pending, active, or suspended working relationship per Identity user while
retaining ended history and allowing a later relationship.

Business-arm memberships use inclusive starts and exclusive scheduled or
explicit ends. A constraint trigger serializes same-member changes by locking
the Workforce parent and rejects overlapping effective intervals for the same
arm, including concurrent inserts, without requiring a cluster extension.
Different-arm intervals may overlap. Future memberships may be ended before
they begin, producing an empty effective interval. State and timeline checks
mirror the executable Workforce model, and delete guards preserve member and
membership history. Rolling back `000031` removes only Workforce-owned tables,
functions, triggers, indexes, and schema; all Identity and existing product
data remains unchanged.

## PostgreSQL validation

Migration `000046` completes `platform.admin` operational grants for Academy
reporting, discipline, graduation, manual payment recording, Workforce,
Consulting, and Content. It does not assign the role to any user or grant legacy
import permissions. Existing instructor-role grants are unchanged. Its rollback
revokes this explicit permission set, including any pre-existing manual grants
of the same permissions to this role; review those before rolling back.

Run `make test-migrations` while the repository's Compose PostgreSQL service is
available on port 5435. The integration test creates a uniquely named temporary
database, validates the complete apply, partial rollback, full rollback, and
reapply lifecycle plus the resulting schemas, tables, indexes, and constraints,
and removes that database after the test. Override
`MIGRATION_TEST_DATABASE_URL` when validating against another PostgreSQL
instance.

Migration `000047` adds `academy.instructor.administer` and grants it to the
existing `platform.admin` role. Rollback removes this grant and permission;
PostgreSQL refuses permission deletion if another role was manually granted it.

The unpublished local reporting fix is migration `000045`. Local databases that previously applied operational versions 41–43 must use [the guarded reconciliation procedure](../docs/migration/local-schema-reconciliation.md), never a forced migration version. Canonical historical migrations 41–44 are preserved.

Migration `000048` grants `academy.reporting.read` to the standard
`academy.instructor` role. Instructor reporting still requires a current
assignment to the exact course; this does not grant global admin reporting.
Rollback removes this specific grant, including a pre-existing manual grant of
the same permission to that role. Reapply restores it. V1 Academy apply approval
now requires an explicitly reviewed clean schema-48 target; schema-47 approvals
must be reviewed and signed again before any import. No import is run by this
migration.

Migration `000049` creates the private admin operational inbox and grants
`admin.notification.read` to `platform.admin`. Recipients and reads also require
the current owning-domain permission. Notices deduplicate on event/recipient/
kind/subject, expire after 180 days, and have immutable content/read history.
Down removes only this inbox and entry permission; re-up does not replay
already acknowledged outbox events. The exact reviewed V1 apply target is now
schema 49; schema-48 approvals require fresh review/signatures. No import is
run. See [admin notifications](../docs/architecture/admin-notifications.md).

Migration `000050` adds Identity-owned basic account profiles with optimistic
versions. It does not populate profiles from Academy or rewrite existing
applications, alumni, or graduation data. Down refuses to erase saved profiles.
The exact V1 Academy apply target is now schema 50; older approvals require
renewed review/signatures. No import is run by this migration.

Migration `000056` adds immutable historical session/attendance receipts and a
dedicated, initially unassigned `academy.legacy_learning.apply` permission.
Receipt-backed historical inserts may represent ended classes for completed
cohorts and learners without reopening live participation. Live writes retain
their existing scope checks and mandatory meeting URLs. Down refuses to erase
populated provenance; an empty down/up restores the original live gates. The
exact reviewed import target is schema 56, requiring fresh signed approvals.
See [historical learning import](../docs/migration/learning-sessions-import.md).

Migration `000057` adds immutable legacy assignment definitions and result
evidence, separate from operational assignments/grades. Original source fields
and separate import/reviewer provenance are retained without invented authors,
graders, grading times or thresholds. Native curriculum/enrollment scope is
enforced; no live rules or automatic grants change. Empty down/up is reversible;
populated down refuses to erase history. The exact reviewed import target is
schema 57 and needs fresh signatures. See
[assignment history import](../docs/migration/assignment-history-import.md).
[Migration 58](../docs/migration/assignment-media-binding.md) adds immutable
historical assignment file bindings. Empty rollback is supported; populated
rollback refuses to erase bindings. The exact reviewed import target is now 58.
