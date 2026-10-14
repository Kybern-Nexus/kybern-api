# Academy Domain Models

## Purpose

This document records the persistence-neutral Academy contract implemented in
`internal/academy`. Migration `000005_academy_models` preserves these
relationships and invariants in the `academy` schema. Database rows, HTTP
payloads, event payloads, and Identity principals remain separate
representations mapped through explicit adapters.

## Ownership and hierarchy

Kybern uses a cohort as a global intake that offers one or more independently
managed courses:

```text
Cohort
  `-- Course -- CourseInstructorAssignment -- stable Identity user IDs
        |-- CurriculumVersion -- CurriculumReview
        |       `-- CurriculumWeek -- CurriculumMaterial
        `-- Application -- stable applicant user ID
              |-- ApplicationProfile
              |-- SeatReservation
              `-- Enrollment
```

Every cohort has its own course records. For example, Cohort 2 DevOps and
Cohort 3 DevOps are distinct courses even when Cohort 3 starts from a clone of
Cohort 2's approved curriculum. A course code is therefore unique within its
cohort rather than being a global reusable course definition.

Academy defines its own identifier types and never imports Identity domain
entities. User IDs are stable cross-module references, not copied user records.
The administration service verifies administrator and instructor capabilities
through a narrow permission-evaluation port; Academy does not query `auth`
tables or create cross-schema user foreign keys.

Billing remains the only financial source of truth. Academy contains no payment
ledger, transactions, gateway references, webhook receipts or Paystack state. Live
enrollment consumes verified Billing causation. Historical import receipts retain
an immutable settlement assertion for audit (including amount/currency), not a
second balance or a source of current payment state.

## Cohorts

A `Cohort` is an intake and calendar shared by its available courses. It has a
bounded code, name, optional description, overall capacity, application window,
and delivery window. Capacity is between 1 and 10,000. Applications close no
later than delivery begins, and delivery has a non-empty interval.

The normal lifecycle is:

```text
draft -> accepting_applications -> applications_closed -> active -> completed
   \                 \                    \                \
    +-----------------+--------------------+----------------> cancelled
```

The configured application interval is half-open: the opening instant is
included and the closing instant is excluded. Completion and cancellation are
terminal. ENR-003 must refuse to open a cohort that has no published course.

## Courses and instructor assignments

A `Course` belongs to exactly one cohort. It starts in `draft`, may become
`published`, and may then become terminal `archived`. Publication and admissions are separate. A new course starts in draft with
admissions closed. Publishing an approved curriculum makes the programme public;
opening applications is an explicit per-course operation. The intake window and
shared cohort capacity continue to apply. Closing registration preserves the
publication, curriculum, held payment journeys and enrolled learner access.

Administrators may create and publish courses while the parent cohort is `draft`
or `accepting_applications` or `applications_closed`. Course setup is locked
when the cohort enters teaching or a terminal lifecycle state. Both the
application service and the transaction recheck this rule. Publishing still
requires an approved curriculum, and public catalogue visibility still requires
positive tuition and the cohort's current application window.

Every new course requires an active `lead` instructor assignment. The assignment
records the stable instructor user ID, stable assigning-admin user ID, role,
assignment time, and optional revocation actor, reason, and time. `assistant`
assignments are also supported, while exactly one active lead is the persistence
and administration invariant. Replacing a lead must create the replacement,
point the course at it, and revoke the previous assignment atomically.

An active assignment authorizes only its specific user and course. The Academy
use case must additionally verify the user's active `academy.instructor` Identity
role. Administrators create cohorts and courses, assign instructors, review
curriculum, and control course/cohort lifecycle. Assigned instructors manage the
curriculum of their own courses but cannot approve their own work.

A course can be published only with an approved curriculum version belonging to
that course. Publication cannot be backdated before approval.

## Curriculum versions, cloning, and review

Private GET `/v1/academy/curricula/{versionID}/reviews` returns paginated,
immutable decisions and feedback for an exact version, newest first. It uses the
private curriculum-content read policy: a curriculum manager needs an active
assignment for that exact course; curriculum reviewers may read non-draft
versions. Learners and public callers cannot read review history. The response
is `no-store` and reviews remain available after edits and resubmissions.


`CurriculumVersion` is the immutable-publication and review envelope for an
ordered content snapshot. It belongs to one course, has a positive version
number, records its instructor author, and optionally points to the approved
version from which it was cloned.

Each version owns zero to 104 ordered `CurriculumWeek` rows while it is being
drafted. A week has a bounded title and optional summary, and owns zero to 100
ordered `CurriculumMaterial` rows. Materials use one of `link`, `document`,
`video`, or `repository`, with a bounded title, optional description, and an
absolute HTTPS URL without embedded credentials or a fragment. Positions are
contiguous in the aggregate and unique in PostgreSQL.

An instructor can replace the complete snapshot only when they authored the
version, still hold an active assignment for that exact course, have the
curriculum-management permission, and the version is `draft` or
`changes_requested`. The replacement uses the version's `updated_at` as an
optimistic lock. Week and material IDs are server-generated snapshot-local
identifiers; replacing editable content may generate new IDs, so downstream
submissions must not reference them before publication. Submitted and approved
content is immutable at both the service and database boundaries. Submission
requires at least one valid week.

The review lifecycle is:

```text
draft -> in_review -> approved
             |
             v
      changes_requested -> in_review
```

Only the instructor who authored the version may submit or resubmit it. A
reviewer must be a different stable user. A change request requires bounded
feedback; approval records a separate immutable `CurriculumReview`. Each review
has its own ID so resubmission and later approval do not erase the earlier
feedback. Authorization that the reviewer is an administrator belongs to the
application use case.

The hybrid reuse rule is:

1. Create a new course record under the new cohort and assign its instructor.
2. Select any approved curriculum version as the source.
3. Create a new, independent `draft` version for the new course with
   `SourceVersionID` pointing at that source.
4. Copy the source's ordered weeks and materials in the same transaction that
   creates the version, assigning independent week and material IDs. External
   immutable media URLs may be reused.
5. Let the new instructor edit and submit the draft through the normal review
   process.

Cloning never creates another approved version and never mutates or live-links
the source. It may clone the most recent approved version or a specifically
selected historical approved version, including a version from another cohort.
ACY-001 owns weeks, materials, physical content copying, and the corresponding
database/API implementation. Assignments and grading remain ACY-004.

Reviewers may read a submitted snapshot but cannot mutate it. After an approved
version is published on its course, only a user with an active enrollment for
that exact course can read the learner route. A suspended, completed,
cancelled, or differently enrolled user is denied.

## Class sessions and recordings

A `ClassSession` is a course-delivery record, not reusable curriculum content.
It belongs to one course, the course's exact published curriculum version, and
one week in that version. The database enforces all three links and requires the
15-minute-to-12-hour session window to fit inside the owning cohort schedule.
Cloning curriculum therefore never copies past meeting links, schedules,
recordings, or attendance into a new cohort.

An administrator with `academy.course.administer` may manage any course session.
An instructor requires both `academy.session.manage` and an active instructor
assignment for the exact course. The assignment is checked once at the service
boundary and again inside each write transaction so revocation cannot race a
mutation. Active learners may read sessions only for their exact enrolled
course. Meeting URLs are absolute HTTPS locations and remain visible to
managers. Learners obtain the URL only from the attendance join operation so a
normal list/detail read cannot bypass attendance recording.

Scheduled, live, and completed are derived from the stored UTC start/end window
at read time. This avoids a polling worker and a stored status that can drift
when a process is unavailable. Cancellation is the only persisted terminal
state. Sessions are never hard-deleted because ACY-003 attendance will reference
their stable identity.

Rescheduling is allowed only before a session begins. It uses the session's
`updated_at` as an optimistic lock and appends an immutable record containing
the old window, new window, actor, bounded reason, and decision time in the same
transaction. Recordings are independent, ordered, immutable HTTPS records so a
session can publish up to 20 parts without overwriting earlier evidence.
Publication is allowed only after the session starts and is also concurrency
protected.

Creation, rescheduling, cancellation, and recording publication each enqueue an
outbox event atomically. Logs and event payloads contain stable identifiers,
bounded operation/status values, and counts only—never meeting or recording
URLs, session titles, or reschedule/cancellation reasons. Gateway HTTP telemetry
continues to cover all routes through the common request instrumentation.

## Attendance evidence

An `AttendanceRecord` binds one class session to one exact-course enrollment
and learner user ID. Composite foreign keys prevent cross-course records, and a
unique session/enrollment key makes joining idempotent. Learners use a
CSRF-protected `POST` join operation from 15 minutes before a non-cancelled
session starts until its end. The operation records attendance and returns the
HTTPS meeting URL as JSON; it is deliberately not a state-changing `GET` or an
HTTP redirect.

The first join time and record identity are immutable, and attendance evidence
cannot be hard-deleted. Repeat joins keep that
first evidence, advance only the latest join time, and do not emit another
domain event. Both the service and a deferred database trigger require the
enrollment to be active, activated before the join, and owned by the session's
exact course. Concurrent repeats serialize on the enrollment and preserve one
record.

Once the first attendance record exists, the session schedule is frozen at the
database boundary so early entry cannot be detached from a later reschedule.
Managers may still cancel the session; cancellation preserves both the session
and its attendance evidence for audit while excluding it from learner history.

Active and completed learners can read their course history. Sessions that
started after initial activation are labelled `recorded` or `unrecorded`;
missing evidence is not called `absent` and no compliance rate is calculated.
That distinction is intentional because the current Enrollment model does not
retain every historical suspension interval. Administrators and actively
assigned course instructors can read the recorded attendee roster, including
Academy-owned application-profile names. Manual overrides, absence decisions,
duration tracking, and conferencing-provider webhooks remain future policy.

Only the first join atomically enqueues `academy.attendance.recorded.v1`. Its
payload contains the attendance, enrollment, course, session, user, and actor
identifiers plus a bounded status. Meeting URLs and learner names never enter
the outbox or structured mutation logs.

## Applications and enrollments

An `Application` records a stable Identity user selecting one published course
inside one application-accepting cohort. The normal public journey has no
administrator approval step. Pending and active Identity users may apply;
suspended and deactivated users may not. The ENR-007 passwordless HTTP boundary
creates or reuses a pending Identity user, verifies email ownership, and issues
a 24-hour application-only session before any profile data can be read or
mutated. This preserves credential provisioning after payment without making
email address alone an authorization credential.

Application-form PII and free-form answers live in a separate one-to-one
`ApplicationProfile`. They are never copied into Academy events. Starting an
application creates a resumable `draft` keyed by the authenticated stable user
ID and course ID. The profile accepts partial autosaves, including an explicit
unanswered state for the laptop question. Academy returns missing field names,
and the frontend derives the next form section rather than persisting a brittle
UI page number. A draft does not consume cohort capacity.

Submitting a complete draft atomically creates a 30-minute `SeatReservation`
and consumes cohort capacity while the learner completes checkout. Expired holds stop consuming capacity;
an explicit expiration command makes that timeout visible for a scheduler or
retry flow. The same application can then be renewed with a new reservation
only while the cohort and course still accept applications, preserving the
one-application-per-user-and-course invariant. Withdrawal releases an unexpired
hold.

The application lifecycle is:

```text
draft -> payment_pending -> seat_confirmed
  |          |              (verified Billing outcome only)
  v          +-> expired -> payment_pending (renewed checkout)
abandoned    +-> withdrawn
  |
  +-> draft (explicit restart before purge)
  +-> purged (after recovery retention)
```

Repeated starts and submissions are idempotent. A returning authenticated
learner receives one of the stable next actions `complete_application`,
`continue_to_payment`, `restart_application`, `payment_required`, `renew_payment_window`,
`access_provisioning`, `enrolled`, or `withdrawn`. When payment is still due,
Billing—not Academy—must reuse or safely recreate the provider checkout session.
Anonymous email lookup is deliberately not exposed: Identity must first verify
email ownership (for example with OTP or a one-time magic link), then Academy
resumes by stable user ID. This avoids account enumeration and application
hijacking while still allowing an email-based return journey.

Draft retention is deliberately separate from payment expiry. Thirty days of
inactivity marks only a draft as `abandoned`; no capacity changes because a
draft has no reservation. During the next 30 days the learner may explicitly
restart the same course-scoped record and continue with the saved form answers.
After that recovery window, the worker atomically deletes the private profile
and abandoned application in bounded PostgreSQL `SKIP LOCKED` batches. A later
visit starts a new record. Payment-pending and confirmed records are excluded
because Billing reconciliation and enrollment retention follow different
policies.

Billing remains the sole financial source of truth. Academy stores no amount,
gateway reference, installment balance, or webhook receipt. Billing decides
whether a verified full payment or configured initial installment qualifies to
confirm the seat, then calls the dedicated boundary with its stable event ID.
That ID is unique and makes replay idempotent. An administrator cannot accept,
reject, or manually first-activate an ordinary application.

An `Enrollment` is created only when Billing confirms a reserved seat and
retains the application, cohort, course, and applicant IDs. It starts as pending
access:

```text
pending -> active -> completed
   |          |  \
   |          |   +--> cancelled
   |          +------> suspended ------> active
   |          +------> disqualified ---> active
   +-----------------> cancelled
```

Only active enrollment permits access to the selected course. Suspension and
cancellation require bounded operational reasons. Reactivation clears current
suspension details but retains the original activation timestamp. Completion
and cancellation are terminal. Disqualification is a distinct disciplinary
outcome and may be explicitly reversed after an approved appeal or correction;
it is never represented as ordinary cancellation.

## Validation and persistence requirements

All identifiers are canonical UUID strings. Text is bounded and rejects
surrounding whitespace. State-specific timestamps must be present, mutually
consistent, and within their model timeline. Invalid stored models return
`ErrInvalidModel`; illegal lifecycle commands return `ErrInvalidTransition`
without partially mutating the entity.

Migration `000005_academy_models` adds reversible constraints for:

- courses referencing cohorts, with course codes unique inside a cohort;
- one active lead assignment per course and a required lead pointer on every
  course, inserted or replaced atomically through deferred relationship checks;
- no cross-schema foreign keys to Identity user rows;
- curriculum versions and database-enforced immutable review rows, with
  approved-source lineage;
- applications whose course belongs to their recorded cohort; and
- application profiles isolated from status and event data;
- capacity-owning seat reservations with unique active application and Billing
  event constraints; and
- enrollments retaining the payment-confirmed application, course, cohort, and
  user.

Migration `000015_academy_curriculum_content` adds ordered weeks and materials,
editable-state triggers, and the non-empty-submission constraint. The
repository commits complete snapshot replacement and
`academy.curriculum.content_replaced.v1` in one transaction; its event payload
contains only stable IDs and aggregate counts, never titles, summaries,
descriptions, or URLs.

Database constraints enforce structural relationships and lifecycle consistency;
ENR-003 adds the administrator/instructor repository and authorization use cases,
while ENR-004 adds applicant and learner workflows.
ENR-005 activates pending enrollment only from a verified, idempotently consumed
Billing outcome after Identity has provisioned the active user as an Academy
student.

## Application and enrollment workflow boundary

`ApplicationEnrollmentService` implements ENR-004. It verifies applicant
eligibility through a narrow Identity port and supports idempotent start/resume,
partial profile autosave, progress lookup, and complete-draft submission. Draft
creation persists the application and private profile without taking capacity;
submission locks the cohort and atomically creates the expiring reservation and
outbox events. Capacity counts all non-cancelled enrollments plus unexpired held
reservations. Migration `000006_academy_application_uniqueness` preserves one
application per user and course; migration
`000007_academy_self_service_enrollment` adds the corrected draft and payment
states, nullable partial-profile fields, reservation integrity, and
Billing-event idempotency.

ENR-007 publishes public, offset-paginated catalog reads for cohorts currently
inside their application window and published courses with positive
server-owned tuition. Application HTTP operations accept either a normal
Identity session or the email-verified scoped applicant session. CSRF and
trusted-origin checks apply to both. The contract exposes missing form fields
and `nextAction`, so a returning learner resumes the same course-scoped record
and goes directly back to payment when appropriate.

`ConfirmApplicationPayment` is a non-admin Billing boundary. It verifies the
event payer against the application's stable user, confirms the
held reservation, marks the application `seat_confirmed`, creates exactly one
pending enrollment, and commits all events in one transaction. A replay of the
same Billing event returns the existing enrollment; a different Billing event
or payer cannot claim an already-confirmed application. Qualification uses the
provider settlement time, so worker delay cannot wrongly expire a payment that
completed inside the reservation window.

`ActivateEnrollmentFromPayment` is the only first-access activation boundary.
It requires the same confirmed application, payer, reservation, enrollment,
and Billing event, then atomically advances `pending` to `active` and publishes
`academy.enrollment.activated.v1`. Replays return the existing active
enrollment. The administrator lifecycle deliberately remains unable to perform
first activation.

ENR-006 consumes that activation event through orchestration rather than adding
notification concerns to Academy. Before issuing any setup secret, it verifies
the event payload against the persisted active enrollment, course, cohort, and
email-verified Identity owner. Course and cohort labels become bounded template
parameters; Academy event payloads continue to contain identifiers only.

Post-activation lifecycle administration uses
`academy.enrollment.administer`, optimistic `updated_at` comparisons, and
atomic status events. It covers suspension, reactivation, completion, and
cancellation. The service deliberately refuses to turn a pending enrollment
active through the administration path. Repository list reads are capped at 100 records until ENR-007
defines public pagination. Event payloads contain stable IDs and bounded status
metadata, not email addresses or application prose.

## Administration application boundary

`AdministrationService` implements the ENR-003 course/cohort control plane. It
uses four stable, least-privilege Identity permission keys:

- `academy.cohort.administer` controls cohort creation and lifecycle;
- `academy.course.administer` controls course creation, instructor assignment,
  lead replacement, publication, and archive;
- `academy.curriculum.manage` permits an actively assigned instructor to create,
  clone, submit, and resubmit only that course's curriculum. Active course
  instructors can read versions created by other instructors; content replacement
  remains restricted to the creator of an editable version; and
- `academy.curriculum.review` permits an administrator to request changes or
  approve submitted curriculum, subject to author/reviewer separation.

Course creation and its required lead, lead replacement, curriculum review, and
every state mutation plus its outbox event commit in one PostgreSQL transaction.
Optimistic `updated_at` comparisons reject lost writes with a typed concurrent
update error. Repository reads reconstruct and validate domain models; list
queries are capped at 100 records until ENR-007 defines public pagination.

Opening cohort applications additionally requires a published course. Target
instructors must hold the curriculum-management permission before assignment,
and curriculum changes require both that Identity capability and an active
Academy assignment for the exact course. Event payloads contain only stable IDs,
bounded state, and operation metadata—never email addresses or curriculum
content.

## Assignment delivery and grading boundary

ACY-004 keeps assignment definitions inside the course's exact published
curriculum version and week. An administrator with course administration may
manage any course; an instructor must hold `academy.assignment.manage` and have
an active instructor assignment for that exact course. A definition declares
its opening/deadline window, maximum and passing scores, and whether a safe
HTTPS repository, files, or both are required. Definitions use optimistic
updates and become immutable once open or once any learner has submitted.

An active enrollment owns one logical submission per assignment. Each attempt
appends an immutable revision with a bounded repository URL, comment, and up to
ten ordered file metadata records. Pending and failed work may be resubmitted
before the deadline, up to twenty revisions; passed work is terminal. Backing
object keys must be learner-prefixed and path-safe, but are never returned by
the HTTP API or written to logs/events. ACY-004 records only the business
metadata and checksum. Upload/download authorization now uses the private Gateway workflow and Platform
S3 adapter described in [`assignment-media.md`](assignment-media.md). Assignment
acceptance uses a synthetic S3 server; deployment policies and orphan cleanup
remain OPS-006. Actual production AWS storage is not required for local tests.

Each grade is an immutable revision tied to the submission's current revision.
The server and database derive `passed` or `failed` from score and the assignment
threshold; clients cannot choose an inconsistent outcome. Corrections must name
and supersede the current grade, while expected revision and grade identifiers
reject stale instructors. Feedback is required and bounded. PostgreSQL commits
definitions, submissions, revisions, grades, and privacy-safe identifier-only
outbox events atomically.

## Break-It Lab boundary

ACY-005 makes every Break-It Lab an exact-course resource. Course
administrators may manage any lab; instructors require `academy.lab.manage`
plus an active assignment for that exact course, checked again inside each
write transaction. Drafts carry a bounded UTC open/close window inside the
cohort and may use optimistic updates. Publication freezes the challenge
scenario, broken artifact, official solution, and window. Runtime phase is
derived as draft, scheduled, open, closed, or archived instead of relying on a
polling worker to keep stored state current.

Only active exact-course learners can submit while a published lab is open.
One logical submission belongs to the lab/enrollment pair, while each attempt
appends an immutable proposed-fix revision. A manager review is also an
immutable record targeting the current revision; expected revision and current
review identifiers reject stale decisions. Changes-requested work may be
resubmitted before close, but accepted work is terminal. Discussion comments,
replies, reactions, mentions, and media remain ACY-006 rather than being stored
inside the lab aggregate.

Winner selection is an immutable award, not V1's mutable boolean. It is allowed
only after close and only for the submission's accepted current revision.
Multiple submissions may win, but the same submission cannot receive a second
award. Anonymous showcase reads return only closed labs, their official
solution, and explicitly selected winner fixes and names. Active challenges,
non-winning work, review feedback, and learner identifiers stay private.
Database triggers independently enforce exact-course enrollment, the open
submission window, append-only history, review/current-revision consistency,
and winner eligibility. All mutations publish identifier-only outbox events in
the same PostgreSQL transaction.

## Discussion boundary

ACY-006 makes discussions exact-course resources rather than the global V1
thread pool. Active learners may create, reply, edit their own current content,
and react. Completed learners retain read access but cannot add new content.
Administrators may moderate any course; instructors require
`academy.discussion.moderate` plus an active assignment for that exact course,
and the assignment is checked again inside every write transaction.

Threads use the closed `learning`, `question`, and `debugging` categories.
Thread and reply edits append immutable revisions and require the caller's
expected `updated_at`, preventing silent lost writes. Resolution is terminal
for new replies. Removal is a soft moderation state with a bounded reason;
revisions, mentions, media metadata, reactions, endorsements, and events are
never destructively deleted. Instructor endorsements are single immutable
awards rather than V1's mutable boolean.

Mentions are explicit Identity user IDs, not reparsed display text, and the
database requires each target to be an active/completed learner or assigned
instructor in the exact course. Reactions are a closed set and use idempotent
PUT/DELETE semantics backed by one durable row per actor/entity/type. Media is
bounded, checksum-addressed metadata with an author-prefixed opaque object key.
The key is accepted only at the write boundary and is excluded from HTTP
responses, logs, and events; actual uploads and signed reads remain OPS-006.

All discussion mutations and identifier-only outbox events commit atomically.
ACY-007 may consume those IDs for notification preferences and delivery, but
discussion persistence does not send notifications or place transient state in
Redis. PostgreSQL remains authoritative for access, concurrency, history, and
moderation; Redis may later support caching without becoming a correctness
dependency.

## Notification boundary

ACY-007 projects committed Academy outbox events into a durable per-user inbox.
The worker selects recipients from exact-course state and inserts one row per
event, recipient, closed notification kind, and typed subject. Replays use the
database uniqueness key, self-actions are suppressed, and an explicit mention
replaces the generic reply notification for the same recipient. Projection is
preference-aware, but an absent preference row safely means all three in-app
categories are enabled.

Notification rows contain no authored message or action URL. The frontend maps
the closed kind and subject identifiers to localized presentation and approved
routes. PostgreSQL owns history, unread state, preferences, replay safety, and
180-day expiry; Redis is not part of correctness. Preference replacement uses
an expected version and advances the stored version atomically. Academy stores
future email-channel intent but does not call a provider: provider adapters and
delivery policy remain OPS-007.

The authenticated API lists paged history, filters unread rows, returns an
unread count, idempotently marks one or all rows read, and reads or replaces the
caller's complete preference document. Recipient ownership is part of every
query, so a valid notification UUID cannot be used to read or mutate another
user's inbox.

## Installment access boundary

ACY-008 adds course-owned installment terms and an application-owned plan
selection without making Academy a financial ledger. Billing owns tuition
obligations, transactions, allocations, receipts, and installment balances.
Academy owns only the selected plan, the cohort/course terms used to initialize
it, and the enrollment's current access projection.

A verified qualifying initial installment may create and activate the
enrollment exactly once. Later installment events never provision another
enrollment or student role. When Billing reports an uncovered installment past
its configured grace period, the worker appends an immutable
`EnrollmentPaymentLock` and points the enrollment at that current lock. Access
checks require both an active enrollment and no payment lock, so curriculum,
sessions, attendance, assignments, labs, and discussions share the same
payment-access rule. This lock is separate from disciplinary suspension and
does not rewrite enrollment lifecycle status.

Once Billing allocation covers every overdue cumulative amount, reconciliation
releases the lock and clears only the current pointer. The historical row keeps
the installment, lock time, release event, and release time for audit. The
learner billing read composes ownership from Academy with server-owned Billing
facts; knowing another enrollment UUID is insufficient to read its balance or
receipts.

## Disciplinary boundary

ACY-009 scopes discipline to the exact `Enrollment`, not the global Identity
user. A learner can therefore retain their platform identity and unrelated
product access while a specific cohort/course record carries a warning,
probation, suspension, or disqualification. Identity remains responsible only
for authentication and the `academy.discipline.manage` permission.

`DisciplinaryAction` is the durable ledger. Every row retains the enrollment,
cohort, course, learner, type, required reason, issuing administrator, and
timeline. Warnings are permanent recorded evidence. Probation, suspension, and
disqualification are active until an authorized resolution records its own
actor and required note. PostgreSQL permits at most one active action of each
type per enrollment, and optimistic timestamps reject stale resolution.
Warnings never automatically escalate: suspension and disqualification are
separate, explicit administrative decisions rather than side effects of a
counter.

Probation and warnings do not alter course access. Suspension changes the
enrollment lifecycle to `suspended`; disqualification changes it to the
distinct `disqualified` state. Resolving either restores `active`, but leaves
`PaymentLockID` untouched. Consequently access still requires both an active
disciplinary lifecycle and no Billing-owned payment lock.

The action row, any enrollment transition, and an identifier-only outbox audit
event commit in one transaction. Operational logs and outbox payloads contain
identifiers, type, and state but omit the private reason and resolution text.
Authorized administrators can read an enrollment's history, while a learner
can read only the history belonging to their own enrollment.

## Capstone, graduation, and alumni boundary

ACY-010 replaces V1's single global-student capstone and global `graduated`
status with an exact-enrollment lifecycle. One `Capstone` is resumable for one
enrollment; each submission snapshots the current draft into an immutable
`CapstoneRevision`. A required-feedback change request or an approval is an
immutable `CapstoneReview` bound to that exact revision, so resubmission never
overwrites prior work or administrator feedback. A completed learner retains
read access to this history.

There is no separate opaque "eligible student" calculation. An active,
payment-unlocked enrollment with a submitted current revision is the review
queue. Suspension, disqualification, cancellation, an active payment lock, a
stale revision, or a stale optimistic timestamp prevents graduation. Identity
supplies only the stable actor and learner IDs and evaluates
`academy.graduation.manage`; Academy remains the owner of all learning state.

Approval is one PostgreSQL transaction: it appends the approval review, marks
the capstone approved, creates one immutable `Graduation`, completes the exact
enrollment, creates one published `AlumniProfile`, and appends identifier-only
capstone, enrollment, and graduation events. A failure in any write rolls back
the whole decision. The public profile is a curated snapshot of the application
display name, cohort/course names, approved capstone fields, and explicitly
provided social links. Its stable slug combines normalized display text with a
graduation UUID suffix, preventing same-name collisions without exposing a user
ID.

Alumni removal is a permission-checked soft-unpublish with actor, reason, and
time. PostgreSQL rejects direct profile deletion; graduation, capstone,
revision, and review records are never reset. Public list/detail queries return
only published profiles and omit enrollment, user, application, feedback, and
administrative audit fields. V1 manual graduation bypasses and destructive
project/profile rewrites are intentionally not carried forward.

## Reporting and administration read boundary

ACY-011 exposes two versioned query-time PostgreSQL views over Academy-owned
tables: one row per course for operational rollups and one row per enrollment
for learner progress. They are normal views rather than materialized tables, so
each HTTP response reflects one PostgreSQL statement snapshot and requires no
refresh worker, replay position, or Redis cache to be correct. Supporting
indexes cover the course/status dimensions introduced by later Academy feature
groups.

Every reporting operation requires `academy.reporting.read`. The global
overview additionally requires `academy.course.administer`; an exact-course or
enrollment report may instead be read by an instructor with a currently active
assignment for that exact course. A stable UUID from an unassigned course does
not broaden an instructor's scope. All reads are bounded, deterministically
ordered, and return the database statement timestamp so clients can label the
snapshot accurately.

The course projection counts applications, live seat holds, enrollment states,
payment-lock projections, curriculum review work, delivery activity,
coursework queues, discussions, capstones, and graduations in independent
pre-aggregated relations. This avoids the fan-out multiplication that occurs
when multiple one-to-many tables are joined before counting. Overview totals
are calculated from the same filtered course relation as the returned page.

The enrollment projection reports only Academy-owned display name and stable
identifiers, lifecycle/access state, recorded attendance evidence, coursework
counts, discussion activity, active disciplinary count, capstone state, and
graduation state. It does not expose phone numbers, learning goals, experience
answers, or Identity email data. Sessions since activation are evidence context,
not an absence or compliance denominator, because the current model does not
retain every historical suspension interval.

Academy deliberately does not recreate V1's revenue dashboard query. Billing
remains the financial source of truth, and Identity remains the user source of
truth; a future cross-domain Admin projection must compose those modules through
their application ports or events rather than querying their tables from
Academy.

### Instructor administration

`academy.instructor.administer` authorizes the private admin directory and
instructor-access removal. Migration 47 grants it to `platform.admin` only.
The directory exposes Identity email and status only to this explicit permission;
it includes identities with instructor-role history, not unaccepted invitations.
Staffing mutations additionally require `academy.course.administer`.

The admin gateway exposes a paginated instructor directory, paginated assignment
history, and a reason-bearing change operation. Lead replacement and assistant
assignment delegate to existing Academy domain operations. Assistant removal is
an audited revocation. Non-archived leads must be replaced before instructor
access is revoked. Revocation also ends assistant assignments and pending
instructor invitations in the same transaction. Historical coursework, archived
lead records, student roles, and unrelated Identity roles are retained. An
identity with independent administrative teaching authority is rejected rather
than presenting a misleading successful removal. Self-removal is rejected.

The instructor-admin orchestration records actor, subject, operation, and reason
in the transactional outbox. Existing sessions do not gain new access: each
protected operation continues to check current Identity permissions. Removing
instructor access is not Identity account deletion or staff-employment termination.

## Historical enrollment causation (MIG-003 building block)

Tracked migration 41 distinguishes live checkout causation from imported historical
full settlement. `academy.legacy_enrollment_receipts` is immutable Academy-owned
provenance, referencing an exact confirmed application/enrollment and recording a
Billing assertion (payment/payer/amount/currency/paid instant) and initial graph
digest. Cross-domain Billing/Identity references remain opaque; Academy performs
no cross-schema queries or foreign keys for them.

The internal `legacyenrollment` orchestration composes domain-owned writes in one
caller-owned transaction, Billing before Academy, after imported Identity checks.
Full-payment graph validation and deferred Academy constraints enforce the
relationship; later enrollment lifecycle changes do not rewrite its initial cause.
Receipt-specific checks address affected applications rather than rescanning all
historical receipts on every live lifecycle update.

Live confirmation still needs a real confirmed reservation/Billing event. Imports
create neither fake reservations/events nor access grants/notifications. This
adapter does not verify signed operator intent or authorize replay: the future
import coordinator must bind trusted evidence, stable mappings and immutable
journal provenance before exposure. Installments remain unsupported here.

Empty schema down/up is reversible; populated provenance must not be discarded.
Rollback after imports requires the reviewed pre-import target snapshot. See
[the detailed contract](../migration/academy-enrollment-persistence.md).


### Course admission controls (schema 55)

PUT `/v1/admin/academy/courses/{courseID}/admissions` requires course administration
and optimistic `expectedUpdatedAt`. Opening a course in a draft/closed intake
also requires cohort administration and activates its intake gate atomically;
sibling course flags are unchanged. Cohort-wide opening explicitly enables all
published courses; cohort-wide closure/start/termination closes all course
flags. Public catalogues retain published, positively priced courses for
non-cancelled intakes after registration closes. Apply buttons reflect the
individual flag and current intake window. Server checks cover draft creation,
new seat reservations and reservation renewal; existing held payments may finish.

Migration 55 preserves configured admissions for existing published courses in
accepting intakes; new course publication leaves admissions closed. Downgrade
refuses to silently reopen a published course with admissions closed. V1 import
approval requires exact target schema 55: schema-54 review approvals must be
regenerated, not bypassed. Newly imported programmes require deliberate course
admission configuration before being opened.

### Course payment options

Course administrators can configure or disable installment terms through PUT /v1/admin/academy/courses/{courseID}/payment-options before teaching begins. Tuition is unchanged. Optimistic timestamps and cohort/course locks serialize changes with application submission. Payment-pending installment applications block changes, including expired holds, until resolved; Billing-owned schedules for enrolled learners are never rewritten. Count includes the initial checkout payment. Remaining due dates follow intervalDays from the later of cohort start or initial payment confirmation.

Learning goals are optional application profile input and are not part of completeness checks. Provided values retain the 2,000-character limit.

### Payment return and missed webhook recovery

GET application payment-return resolves only the caller-owned transaction reference to an application and course; no reference is proof of payment. POST owned application payment-check verifies server-selected Paystack references over the authenticated provider API and enters the same immutable receipt/allocation/outbox processing as a signed success webhook. It creates no charge and preserves amount, currency, provider ID and provider paid-at checks. Processing transactions cannot lead to another checkout. Enrollment activation still requires a valid reservation at provider payment time; late or conflicting admissions need review rather than bypassing capacity.

Enrolled application progress includes accountNextStep from an Identity-owned password-presence projection: password_setup for a first password, sign_in for an existing active credential. No password/hash or third-party account lookup is exposed. The staging recovery utility additionally requires a test-mode key, staging database, exact account/application ownership and explicit --confirm.

The staging diagnostic on 2026-10-14 recovered an existing successful test transaction whose paid_at fell within its original reservation. No duplicate charge or application was created. The ordinary enrollment activation/notification flow completed. Provider API verification uses the same User-Agent and authenticated HTTP transport as initialization.
