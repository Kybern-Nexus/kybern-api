# Initial Domain Event Catalogue

## Event Envelope

Every persisted event contains:

- `id`
- `type`
- `version`
- `source`
- `subject`
- `occurred_at`
- `correlation_id`
- `causation_id`
- `payload`

Consumers must be idempotent by event ID.

## Identity Events

| Event | Purpose |
|---|---|
| `identity.user.created.v1` | A platform identity was created |
| `identity.user.email_verified.v1` | A user's email was verified |
| `identity.user.role_changed.v1` | Product or platform access changed |
| `identity.user.suspended.v1` | Access was suspended |
| `identity.user.reactivated.v1` | Suspended access was restored |
| `identity.password.changed.v1` | Credentials changed and sessions may require revocation |
| `identity.security.recorded.v1` | A security-relevant Identity operation was durably recorded |

### Identity security audit payload

`identity.security.recorded.v1` uses a validated payload containing an
allow-listed `operation`, `outcome`, and safe `reason`, the event time, and only
the stable actor, user, credential, session, session-family, invitation, or role
identifiers that exist for that outcome. Bounded client IP and user-agent
metadata may be included for login and session anomaly investigation.

The payload type intentionally has no fields for email addresses, passwords,
password hashes, raw session or CSRF secrets, secret digests, or one-time
tokens. An invalid login for an unknown address uses the fixed
`identity:anonymous` event subject; the submitted address is never copied into
the subject or payload.

The initial audited operations are login/session creation, refresh rotation,
logout revocation, suspicious refresh replay, first-login password change,
password-reset request/completion, first-password setup issue/completion,
email-verification request/completion, and privileged invitation
issue/accept/revoke. Invitation acceptance also publishes
`identity.user.role_changed.v1` and `identity.user.email_verified.v1`;
the first-login, recovered-password, and completed first-password-setup flows
publish `identity.password.changed.v1`.

## Workforce Events

| Event | Purpose |
|---|---|
| `workforce.member.created.v1` | A pending Kybern working relationship was created |
| `workforce.member.status_changed.v1` | A member was activated, suspended, reactivated, or ended |
| `workforce.arm_membership.created.v1` | A member was attached to a Kybern business arm |
| `workforce.arm_membership.ended.v1` | An arm membership was explicitly ended or closed by member offboarding |

These event types are model contracts reserved by WFM-002 and implemented by
WFM-007. Their envelope source is `kybern-api/workforce`, their version is `1`,
and their subject is the affected member or arm-membership UUID. Their payloads
contain only stable member, Identity-user, arm-membership, and actor UUIDs;
bounded relationship, arm, status, and end-trigger values; and effective
timestamps. They exclude names, email
addresses, invitation tokens, credential or session data, contract documents,
compensation, client records, project assignments, and free-form reasons.

Lifecycle state and event insertion share one PostgreSQL transaction. A failed
event insert rolls the state mutation back, while a command replay returns the
stored result without publishing a duplicate. Offboarding publishes one member
status change plus an `arm_membership.ended` event with trigger
`member_offboarded` for every arm it closes atomically; a direct end uses the
bounded trigger `explicit`.

Identity authorization changes continue to use
`identity.user.role_changed.v1`. Workforce lifecycle events do not grant
product or resource authority by themselves.

## Academy Events

| Event | Purpose |
|---|---|
| `academy.cohort.created.v1` | An administrator created a draft cohort |
| `academy.cohort.status_changed.v1` | An administrator advanced or cancelled a cohort lifecycle |
| `academy.course.created.v1` | An administrator created a cohort-owned draft course |
| `academy.course.status_changed.v1` | An administrator published or archived a course |
| `academy.course.instructor_assigned.v1` | An administrator attached a lead or assistant instructor to a course |
| `academy.course.lead_replaced.v1` | An administrator atomically revoked and replaced the current course lead |
| `academy.curriculum.version_created.v1` | An assigned instructor created an independent draft or approved-source clone |
| `academy.curriculum.content_replaced.v1` | An assigned author atomically replaced an editable version's ordered weeks and materials |
| `academy.curriculum.submitted.v1` | An assigned curriculum author submitted or resubmitted a version for review |
| `academy.curriculum.reviewed.v1` | An authorized reviewer requested changes or approved a submitted version |
| `academy.application.started.v1` | An eligible user started one resumable, non-capacity-holding course application draft |
| `academy.application.submitted.v1` | An eligible user selected a course and entered payment-pending state |
| `academy.application.status_changed.v1` | A draft was abandoned/restarted, payment confirmed the seat, checkout expired/renewed, or the applicant withdrew |
| `academy.application.purged.v1` | An abandoned draft and its private profile passed retention and were deleted |
| `academy.seat_reservation.held.v1` | Cohort capacity was reserved for a bounded checkout window |
| `academy.seat_reservation.status_changed.v1` | A reservation was confirmed, expired, or released |
| `academy.enrollment.created.v1` | A verified Billing outcome attached a user to a course within a cohort |
| `academy.enrollment.activated.v1` | Enrollment became usable |
| `academy.enrollment.suspended.v1` | Academy access was suspended |
| `academy.enrollment.status_changed.v1` | An authorized administrator suspended, reactivated, completed, or cancelled an enrollment |
| `academy.assignment.created.v1` | A course assignment definition was created |
| `academy.assignment.updated.v1` | An unopened assignment definition changed before submissions existed |
| `academy.assignment.submitted.v1` | A learner created the first immutable submission revision |
| `academy.assignment.resubmitted.v1` | A learner appended a revision to failed or pending work |
| `academy.assignment.graded.v1` | An immutable grade or explicit grade correction became current |
| `academy.lab.created.v1` | An authorized course manager created a draft Break-It Lab |
| `academy.lab.updated.v1` | An authorized course manager changed a draft lab definition |
| `academy.lab.published.v1` | A draft lab was published and frozen |
| `academy.lab.archived.v1` | A closed lab was archived without deleting history |
| `academy.lab.submitted.v1` | A learner created the first immutable lab submission revision |
| `academy.lab.resubmitted.v1` | A learner appended a new immutable lab submission revision |
| `academy.lab.reviewed.v1` | A manager appended an immutable decision on the current revision |
| `academy.lab.winner_selected.v1` | Accepted current work received an immutable post-close winner award |
| `academy.discussion.thread_created.v1` | An exact-course participant created a thread and its first immutable revision |
| `academy.discussion.thread_updated.v1` | The author appended a new immutable thread revision |
| `academy.discussion.thread_resolved.v1` | The author or an authorized manager resolved a thread |
| `academy.discussion.thread_removed.v1` | The author or an authorized manager soft-removed a thread |
| `academy.discussion.reply_created.v1` | An exact-course participant appended a reply |
| `academy.discussion.reply_updated.v1` | The reply author appended a new immutable revision |
| `academy.discussion.reply_removed.v1` | The author or an authorized manager soft-removed a reply |
| `academy.discussion.reaction_set.v1` | A participant idempotently activated a closed-set reaction |
| `academy.discussion.reaction_removed.v1` | A participant idempotently deactivated a reaction |
| `academy.discussion.reply_endorsed.v1` | An authorized exact-course manager added the reply's immutable endorsement |
| `academy.session.scheduled.v1` | A class session was scheduled |
| `academy.session.rescheduled.v1` | A class session time changed |
| `academy.session.cancelled.v1` | A class session was cancelled without deleting its history |
| `academy.session.recording_published.v1` | An ordered recording was appended after the session started |
| `academy.attendance.recorded.v1` | A learner's first exact-enrollment join was recorded |
| `academy.capstone.submitted.v1` | A capstone entered review |
| `academy.capstone.reviewed.v1` | The current submitted capstone revision received an approval or change request |
| `academy.graduation.approved.v1` | A student graduated |
| `academy.alumni.unpublished.v1` | An administrator removed a graduate profile from the public directory without deleting history |

Academy administration payloads contain the operation, actor ID, affected
Academy IDs, resulting status or review decision, and instructor/source IDs when
applicable. They deliberately exclude Identity profiles, email addresses,
curriculum content, and free-form review feedback. The state mutation and event
insert share one PostgreSQL transaction; a failed event insert rolls the
administration mutation back.

Class-session payloads additionally contain only session, course, curriculum
version/week, actor, optional recording identifiers, and the derived bounded
status. Meeting/recording URLs, titles, and reschedule/cancellation reasons are
deliberately excluded; consumers resolve current authorized projections by ID.

Attendance payloads contain only attendance-record, enrollment, course,
session, learner-user, and actor identifiers plus the bounded `recorded` state.
Repeat joins update the latest join timestamp without producing duplicate
events. Meeting URLs and Academy-owned learner names are excluded.

Assignment payloads contain only assignment, course, curriculum version/week,
submission, revision, grade, actor identifiers, bounded revision/score values,
and the derived pass/fail state. Repository URLs, file object keys, filenames,
comments, learner profile names, and free-form grading feedback never enter the
outbox. Definition, revision, or grade state and its event commit atomically.

Break-It Lab payloads contain only lab, course, submission, revision, review,
winner, and actor identifiers plus bounded operation and phase values. Challenge
scenarios, broken artifacts, official solutions, proposed fixes, review
feedback, winner citations, and learner profile names never enter the outbox.
Definition changes, publication, revision appends, reviews, and winner awards
commit atomically with their event.

Self-service enrollment payloads contain only stable application, reservation,
enrollment, cohort, course, user, and Billing event IDs plus bounded status and
operation values. Application-profile names, phone numbers, current role,
experience, laptop answer, and learning goal never enter the outbox.

`academy.enrollment.activated.v1` drives the enrollment-notification
orchestration. The consumer strictly matches the event IDs and activation time
to the current active enrollment, loads the course/cohort and verified Identity
user through owning-module ports, then issues a short-lived setup secret only
after the Platform sender reports ready. The sender receives the activation
event ID as correlation and a token-specific idempotency key. A failed or
ambiguous handoff revokes that token before the outbox attempt is retried, so a
later attempt can send a fresh usable link without persisting raw secrets.

ACY-007 also consumes the supported Academy activity families into the in-app
inbox. Projection reads only committed events, resolves exact-course recipients
from Academy-owned tables, honors versioned category preferences, suppresses
self-notifications, and inserts with a replay-safe uniqueness key. Discussion
mentions are resolved from the immutable revision created at the event time;
an explicitly mentioned thread author does not also receive a generic reply
notification. Stored notifications retain only closed kinds and typed subject
IDs, never free-form messages or URLs. External email/provider delivery is not
performed by this projection.

The current outbox owns one completion state per event. Therefore a worker
without an external sender does not claim `academy.enrollment.activated.v1`:
the event remains durable until one sequential handler can project the inbox
row and complete ENR-006 setup delivery before acknowledging it. This avoids
trading away a learner's account-setup link merely to produce an in-app row.
All other supported Academy inbox events are registered independently.

## Billing Events

| Event | Purpose |
|---|---|
| `billing.payment.initialized.v1` | A gateway payment was created |
| `billing.payment.received.v1` | A verified payment was recorded |
| `billing.payment.failed.v1` | A payment failed |
| `billing.payment.refunded.v1` | A refund completed |
| `billing.installment.overdue.v1` | An installment crossed its due policy |
| `billing.account.settled.v1` | Required charges were fully paid |

### Payment received payload

`billing.payment.received.v1` uses the payment ID as its event subject. Its
payload contains `paymentId`, `transactionId`, `receiptId`, `allocationId`,
`payerUserId`, `purpose`, `subjectId`, `amountReceivedMinor`, `amountDueMinor`,
`allocatedMinor`, `currency`, `paymentStatus`, and `receivedAt`.

The IDs and bounded financial facts let Academy identify the paid application
and consume the event idempotently. The payload deliberately excludes email,
applicant profile data, provider transaction IDs and references, access codes,
signatures, authorization data, provider fees, and raw webhook content.
Settlement mutations, the webhook receipt, and this outbox row commit in one
PostgreSQL transaction. A failed event insert rolls the settlement back; a
successfully recorded webhook replay returns without publishing another event.

### Installment overdue payload

`billing.installment.overdue.v1` uses the installment ID as its event subject.
Its bounded payload contains `installmentId`, `applicationId`, `enrollmentId`,
and `lockedAt`. The event is enqueued in the same transaction that marks the
installment overdue and, when required, creates the enrollment's current
payment lock. It contains no learner profile, balance, provider reference,
checkout secret, or manual-payment evidence.

## Consulting Events

| Event | Purpose |
|---|---|
| `consulting.lead.created.v1` | A consulting enquiry was received |
| `consulting.lead.status_changed.v1` | The lead progressed through its workflow |

`consulting.lead.created.v1` uses the lead UUID as its subject. Its bounded
payload contains only `leadId` and `submittedAt`; names, email, company, role,
message, idempotency digest, and payload fingerprint remain in Consulting and
never enter the outbox. The lead insert and event commit atomically.

`consulting.lead.status_changed.v1` also uses the lead UUID as its subject. Its
payload contains only `leadId`, `from`, `to`, and `changedAt`. The operator UUID,
private intake, internal notes, and free-text transition reason remain in
Consulting. The lead update, immutable status-history row, and event commit in
one transaction; an event failure rolls the other writes back.

CON-003 handles `consulting.lead.created.v1` through Consulting orchestration.
After strict contract validation and a provider-readiness check, it loads the
private lead through a Consulting port and sends the internal
`consulting.lead.received.v1` notification. Its provider idempotency key is
stable across outbox retries. The worker does not register this event type until
both the generic notification sender and internal destination exist, so missing
OPS-007 provider configuration cannot acknowledge or lose a lead alert.

## Content Events

| Event | Purpose |
|---|---|
| `content.project.published.v1` | A project became publicly visible |
| `content.comment.created.v1` | A blog comment was created |
| `content.comment.moderated.v1` | Comment visibility changed |

`content.project.published.v1` uses the project ID as its subject. Its bounded
payload contains `projectId`, `slug`, `version`, and `publishedAt`. The event is
inserted in the same transaction as the publication transition and contains no
profile contact fields, project description, repository content, or actor data.

`content.comment.created.v1` uses the comment ID as its subject and carries only
`operation`, `commentId`, `postId`, nullable `parentId`, and moderation `status`.
`content.comment.moderated.v1` also uses the comment ID as its subject and
carries `operation`, `commentId`, `postId`, `revisionId`, `decision`, and the
resulting `status`. Each event commits with its comment transaction. Neither
payload includes the comment body, display name, visitor digest, user ID, or
moderation reason.

## Delivery Rules

- Business data and outbox records commit in the same PostgreSQL transaction.
- Identity security audit records commit in the same transaction as the state
  they describe. Invalid-login audit records use their own bounded transaction
  because rejected authentication has no business-state transaction.
- Domain adapters enqueue through the Platform outbox repository using the
  transaction supplied by `database.Pool.WithinTransaction`; the repository
  does not open or commit transactions.
- Workers claim bounded batches with `FOR UPDATE SKIP LOCKED`; each attempt is
  owned by one worker until completion, retry, or lock expiry.
- Failed attempts return to `pending` with a future availability time until the
  configured maximum attempt count moves them to terminal `failed` state.
- Expired processing locks are reclaimable so a crashed worker cannot strand an
  event indefinitely.
- Redis may wake workers but is not required for event discovery.
- Handlers must tolerate duplicate delivery.
- Academy inbox projection is idempotent per event, recipient, kind, and
  subject. PostgreSQL remains authoritative; Redis is not required to produce,
  list, or mark notifications.
- Enrollment-notification retries are safely at least once. Every failed or
  ambiguous handoff revokes its setup token; a later attempt sends a new token
  with a different provider idempotency key while retaining the activation
  event as correlation.
- Consulting lead-notification retries reuse a deterministic provider
  idempotency key. An ambiguous first handoff may be attempted again, while a
  conforming adapter/provider produces one logical message.
- The paid-enrollment handler treats a partial payment event as successfully
  observed but does not grant student or course access; a later fully-paid
  event performs the access saga.
- Cross-module handlers use local transactions per owning module and converge
  through replay. They do not pretend multiple module commits are one database
  transaction.
- Failed events use bounded retries and then enter a failed state.
- Admin may request replay through an audited use case.

`academy.course.admissions_changed.v1` records an actor-attributed open/closed decision for one course. It commits with the course update in the transactional outbox. Intake-wide operations remain recorded as cohort lifecycle events.

- `academy.course.payment_options_changed.v1`: emitted atomically when an administrator changes installment options, recording actor and course/cohort references. Existing payment schedules are unchanged.
