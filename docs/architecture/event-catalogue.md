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

## Academy Events

| Event | Purpose |
|---|---|
| `academy.application.submitted.v1` | A cohort application was received |
| `academy.enrollment.created.v1` | A user was attached to a cohort |
| `academy.enrollment.activated.v1` | Enrollment became usable |
| `academy.enrollment.suspended.v1` | Academy access was suspended |
| `academy.assignment.submitted.v1` | An assignment was submitted |
| `academy.assignment.graded.v1` | A submission received a grade |
| `academy.lab.submitted.v1` | A Break-It Lab solution was submitted |
| `academy.session.scheduled.v1` | A class session was scheduled |
| `academy.session.rescheduled.v1` | A class session time changed |
| `academy.attendance.recorded.v1` | Student attendance was recorded |
| `academy.capstone.submitted.v1` | A capstone entered review |
| `academy.graduation.approved.v1` | A student graduated |

## Billing Events

| Event | Purpose |
|---|---|
| `billing.payment.initialized.v1` | A gateway payment was created |
| `billing.payment.received.v1` | A verified payment was recorded |
| `billing.payment.failed.v1` | A payment failed |
| `billing.payment.refunded.v1` | A refund completed |
| `billing.installment.overdue.v1` | An installment crossed its due policy |
| `billing.account.settled.v1` | Required charges were fully paid |

## Consulting Events

| Event | Purpose |
|---|---|
| `consulting.lead.created.v1` | A consulting enquiry was received |
| `consulting.lead.status_changed.v1` | The lead progressed through its workflow |

## Content Events

| Event | Purpose |
|---|---|
| `content.project.published.v1` | A project became publicly visible |
| `content.comment.created.v1` | A blog comment was created |
| `content.comment.moderated.v1` | Comment visibility changed |

## Delivery Rules

- Business data and outbox records commit in the same PostgreSQL transaction.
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
- Failed events use bounded retries and then enter a failed state.
- Admin may request replay through an audited use case.
