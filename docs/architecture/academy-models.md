# Academy Domain Models

## Purpose

This document records the persistence-neutral Academy model implemented in
`internal/academy`. These Go types are the domain contract that ENR-002 must
preserve in the `academy` schema. Database rows, HTTP payloads, and event
payloads remain separate representations mapped by explicit adapters.

## Ownership and relationships

```text
Course
  `-- Cohort
        |-- Application -- stable Identity user ID
        `-- Enrollment  -- accepted Application + stable Identity user ID
```

Academy defines its own identifier types and does not import Identity domain
entities. `UserID` values are stable cross-module references, not a copy of the
Identity user. Academy never queries `auth` tables to validate them.

Billing remains the only financial source of truth. Courses, cohorts,
applications, and enrollments contain no payment amount, transaction, gateway
reference, webhook receipt, or Paystack state. A later Academy use case will
consume a verified Billing event and apply the enrollment activation transition.

## Courses

A `Course` is the durable learning-product definition. Its lowercase code is a
bounded stable machine key; its name and optional description are bounded human
metadata. A new course starts in `draft`, may become `published`, and may then
become terminal `archived`. Only a published course can host cohorts through
the administration use case.

Publication and archive timestamps must agree with the current state and stay
inside the entity's creation/update timeline. Lifecycle methods reject skipped,
repeated, reverse, or post-terminal transitions.

## Cohorts

A `Cohort` is one scheduled delivery of a course. It has a bounded stable code,
name, optional description, capacity, application window, and delivery window.
Capacity is between 1 and 10,000. The application window must be non-empty and
close no later than the cohort starts; the cohort end must follow its start.

The normal lifecycle is:

```text
draft -> accepting_applications -> applications_closed -> active -> completed
   \                 \                    \                \
    +-----------------+--------------------+----------------> cancelled
```

`AcceptsApplicationsAt` additionally checks the configured half-open window:
the opening instant is included and the closing instant is excluded. Completion
and cancellation are terminal.

## Applications

An `Application` records one stable Identity user applying to one cohort. It is
created in `submitted` state. A submitted application can be accepted or
rejected by a stable decision-maker user ID, or withdrawn by the applicant.
Acceptance records no fabricated reason; rejection requires a bounded reason.
Decision and withdrawal fields are mutually exclusive and must agree with the
current state and record timeline.

Accepted, rejected, and withdrawn applications are terminal in this initial
vertical slice. Retrying after rejection requires a separate product-policy
decision rather than silently rewriting history.

## Enrollments

An `Enrollment` links an accepted application, cohort, and applicant user. The
constructor refuses non-accepted applications and creates pending access. Its
lifecycle is:

```text
pending -> active -> completed
   |          |  \
   |          v   +--> cancelled
   |       suspended
   |          |
   |          +--> active
   +-----------------> cancelled
```

Only `active` enrollment permits Academy access. Suspension and cancellation
require bounded operational reasons. Reactivation clears the current suspension
details but retains the original activation timestamp. Completion and
cancellation are terminal. Financial settlement is deliberately absent from
this entity; event idempotency and authorization belong to the later activation
use case and repository transaction.

## Validation and future adapters

All entity and cross-module identifiers must be canonical UUID strings. Text is
bounded and cannot contain accidental surrounding whitespace. State-specific
timestamps must be present, mutually consistent, and contained in the entity
timeline. Invalid stored models return `ErrInvalidModel`; illegal lifecycle
commands return `ErrInvalidTransition` without partially mutating the entity.

ENR-002 must express the same invariants with reversible PostgreSQL migrations
and relationship constraints. ENR-003 and ENR-004 will add repositories and
application use cases. ENR-005 will activate pending enrollment only from a
verified, idempotently consumed Billing outcome.
