# Workforce Domain Models

## Purpose

Workforce records whether a stable Identity user currently works for Kybern
and which Kybern business arms they participate in. It supplies a durable
staff-lifecycle boundary for Academy, Consulting, Contracting, Staffing, and
future independently deployed internal products without becoming a second
Identity system or a general-purpose HR platform.

The Go types in `internal/workforce` are the persistence-neutral contract
preserved by the `workforce` schema and its application-owned repository port.

## Ownership and relationships

```text
Identity User
    |
    | stable user ID only
    v
Workforce Member
    |-- Academy arm membership
    |-- Consulting arm membership
    |-- Contracting arm membership
    `-- Staffing arm membership

Workforce Member + explicit Identity permission
    -> eligible to enter a staff-only application
    -> owning application still authorizes its own resources
```

Workforce stores no email address, name, password, credential, session, role,
student record, instructor profile, contract document, salary, client, or
project assignment. The Identity user ID is a cross-module reference, not
permission to query `auth` tables.

## Workforce member

One `Member` represents one working relationship between a stable Identity
user and Kybern. The initial relationship kinds are `employee` and
`contractor`; these describe how the person works with Kybern, not which
business arm or product they can access.

The lifecycle is:

```text
pending ──> active ──> suspended ──> active
   |           |            |
   `-----------+------------+──> ended
```

- `pending` represents invited or otherwise prepared onboarding that has not
  become an active working relationship.
- `active` is the only state eligible for staff-only application access.
- `suspended` temporarily denies that eligibility without ending the member or
  their arm history.
- `ended` is terminal. It may close a cancelled pending onboarding or a
  previously active relationship.

The first activation time is retained across suspension and reactivation.
Current suspension is cleared on reactivation; immutable lifecycle events and
the later audit records retain historical changes. Status changes use
optimistic versions and server-controlled timestamps.

Ending or suspending a member does not deactivate their Identity user. The
same human may still be a student, alumnus, instructor, client contact, or
another permitted product user.

## Business-arm membership

An `ArmMembership` places one Workforce member in Academy, Consulting,
Contracting, or Staffing. Memberships are independent records, so one member
may belong to several arms concurrently and ending one cannot end another.

Every membership has an inclusive `starts_at` and optional exclusive
`scheduled_ends_at`. It can be explicitly ended before that planned boundary;
the explicit `ended_at` is also exclusive. This permits future-dated
membership and cancellation before it begins without inventing another
Identity or member status.

Effectiveness at time `t` is therefore:

```text
starts_at <= t
AND (scheduled_ends_at is absent OR t < scheduled_ends_at)
AND (ended_at is absent OR t < ended_at)
```

WFM-003 must prevent overlapping unended intervals for the same member and arm
while permitting simultaneous intervals in different arms. Historical rows
are retained rather than overwritten or deleted.

An arm membership is not an Academy instructor assignment, a Consulting lead
assignment, a CMP project assignment, or proof of resource access. Each owning
product keeps those records and applies its own rules.

## Staff-only application entry

`ApplicationAccessRequirement` represents a stable namespaced permission that
Identity owns and evaluates. It is a policy value, not a Workforce grant or
database row. Staff-only entry is permitted only when both are true:

1. the Workforce member is valid and currently `active`; and
2. Identity reports the required namespaced permission as granted.

Staff status alone never grants entry. A permission alone also cannot bypass a
suspended or ended Workforce relationship. The independent product performs a
third, separate decision for the requested client, project, environment, or
operation.

No `cmp.access` catalogue entry is installed in V2. CMP will choose and publish
its stable permission and federation contract when its integration begins.

## Lifecycle events

WFM-007 publishes the following versioned event families through the
transactional outbox:

| Event | Purpose |
|---|---|
| `workforce.member.created.v1` | A pending Kybern working relationship was created |
| `workforce.member.status_changed.v1` | A member was activated, suspended, reactivated, or ended |
| `workforce.arm_membership.created.v1` | A member was attached to a Kybern business arm |
| `workforce.arm_membership.ended.v1` | An arm membership was explicitly ended or closed by offboarding |

The envelope uses source `kybern-api/workforce`, version `1`, and the affected
member or arm-membership UUID as its subject. Payloads contain only member,
Identity-user, arm-membership, and actor UUIDs; bounded relationship, arm,
previous/new status and end-trigger values; and effective timestamps. They
never contain email addresses, names, invitation tokens, credential or session
data, contract documents, compensation, client records, project assignments,
or free-form reasons.

Every new lifecycle state and its event are inserted in one PostgreSQL
transaction through the shared outbox. A failed event insert rolls back the
state change. An idempotent command replay returns the existing result without
publishing another event. Offboarding publishes the member transition and one
`arm_membership.ended` event for each automatically closed active arm in that
same transaction. The bounded `trigger` distinguishes `explicit` from
`member_offboarded` without carrying a free-form explanation.

An Identity role or permission change continues to use
`identity.user.role_changed.v1`. Workforce does not claim ownership of that
authorization state. Cross-module onboarding and offboarding converge through
idempotent orchestration rather than one transaction that writes both schemas.

## Persistence requirements for WFM-003

- one current Workforce member per stable Identity user;
- canonical UUID identifiers and bounded enum values;
- optimistic positive versions;
- lifecycle timestamps consistent with the member state;
- active, future, ended, and historical arm-membership indexes;
- exclusion or equivalent transactional protection against overlapping
  membership intervals for the same member and arm;
- no cascading deletion of Identity, member, or historical membership state;
  and
- fully reversible schema changes validated against real PostgreSQL.

WFM-003 implements the overlap rule with a deferred-capable constraint trigger
that locks the owning member before checking existing intervals. This
serializes concurrent same-member inserts without requiring `btree_gist` or
another cluster extension. Stable Identity user UUIDs deliberately have no
cross-schema database foreign key.

## Repository and lifecycle boundary

WFM-004 implements the `Store` application port and PostgreSQL adapter entirely
inside Workforce. The adapter never imports an Identity adapter or queries an
`auth` table. It only persists the stable Identity user UUID carried by the
domain model.

Lifecycle writes use both row locks and optimistic versions. The member row is
always locked before its arm-membership rows, including when an individual arm
membership ends. This consistent lock order prevents an arm change racing an
offboarding operation from deadlocking or leaving an active membership behind.
Only one of two commands based on the same version may change the record.

The following operations have bounded replay behavior:

- onboarding the same current Identity user with the same relationship returns
  the current member instead of creating a duplicate;
- assigning the exact same active arm and effective window returns the existing
  membership, while a different overlapping window is a conflict; and
- repeating the immediately preceding lifecycle or membership-end command
  returns the stored result, while an older stale version is rejected.

Offboarding ends every current arm membership in the same Workforce database
transaction as the terminal member transition. Suspension retains arm history
but makes the member ineligible for staff entry. Both operations return
`StaffAccessRevocationDue=true`; this is the explicit application-layer signal
that WFM-005 uses to remove staff-only Identity authority. The repository
does not itself write authorization state, so cross-module convergence remains
an orchestration responsibility.

Expected domain conflicts, missing records, invalid transitions, and stale
versions are represented by stable typed errors. Unexpected PostgreSQL details
are mapped to `ErrUnavailable` before they cross the Workforce boundary.
Gateway logs and the `kybern.workforce.operations` counter use allow-listed
operation, outcome, and reason values. They distinguish success, denial,
conflict, and dependency unavailability, inherit the request trace context,
and never record submitted secrets or raw dependency errors.

## Staff invitation and application-access boundary

WFM-005 composes Identity and Workforce through narrow ports in
`internal/orchestration/workforceaccess`; neither module imports the other's
repository. An active Workforce administrator with the explicit
`workforce.member.invite` permission can issue a `workforce.member`
invitation. That baseline role identifies workforce onboarding provenance but
contains no product permission. Reissuing an invitation for the same pending
email retains the stable Identity user and Workforce member, revokes the older
one-time secret, and makes only the newest token usable. Acceptance is
target-constrained and retry-safe, so a consumed token can finish activation
after a transient cross-module failure without creating a second account or
member.

Coarse application access is an Identity-owned role assignment accompanied by
an `auth.staff_application_access_grants` ledger record. A grant is valid only
when the selected namespaced role actually contains the requested namespaced
permission. The orchestration layer checks that both administrator and subject
have active Workforce relationships, then rechecks the subject after the grant;
if the relationship changed concurrently, it revokes the new grant before
returning denial.

Runtime entry is the intersection of an active Workforce member and the
explicit Identity permission. Suspension or offboarding changes Workforce
state first, which makes denial immediate, and then revokes every role
assignment tracked by the staff-access ledger. The Identity user and unrelated
roles remain intact. A failed cleanup returns `ErrConvergencePending` so the
caller can retry while the Workforce status continues to fail closed.

Invitation, grant, and revocation writes enqueue identifier-only security audit
records in the same transaction as their Identity state. The catalog contains
no CMP role, client, organization, project, or resource assignment; concrete
CMP authorization remains owned by the separate CMP product.

## Gateway administration contract

WFM-006 exposes Workforce administration only through the API Gateway. Reads
require `workforce.member.read`; lifecycle changes require
`workforce.member.manage`; business-arm changes require
`workforce.arm_membership.manage`; and application-entry administration keeps
the existing `workforce.application_access.manage` check. Staff invitation
issuance retains the separate `workforce.member.invite` permission. Every
protected mutation also passes the shared session, trusted-origin, and
session-bound CSRF middleware before orchestration runs.

Member and arm-history reads are bounded and return Workforce lifecycle facts
plus the stable Identity user ID. They do not join or serialize an email,
credential, session, password, token, or Identity storage model. Application
access responses identify only the namespaced role and permission catalog keys
associated with the auditable grant. A grant is coarse application entry: the
HTTP surface has no organization, client, project, environment, or assignment
parameter that could be mistaken for independently owned product authority.

The public Workforce invitation acceptance route is deliberately distinct
from the existing administrator/instructor acceptance route. Each flow applies
an invitation-target constraint, preventing a token from being consumed by the
wrong orchestration path. Issuance succeeds only after the configured delivery
adapter accepts the one-time token; neither an issuance response nor an
operational log contains the token or invitee email.

All responses use the shared Gateway envelopes, pagination metadata, no-store
policy, CORS policy, and stable error codes. Optimistic conflicts use
`WORKFORCE_CONFLICT`, while impossible lifecycle moves use the distinguishable
`WORKFORCE_INVALID_TRANSITION`; this lets clients decide whether to refresh or
correct the requested action without parsing PostgreSQL or Go errors.
