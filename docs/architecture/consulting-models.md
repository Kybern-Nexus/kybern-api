# Consulting Models

## Lead capture boundary

Consulting owns the private enquiry that a visitor intentionally submits from
the separate public website. `POST /v1/consulting/leads` accepts the V1 contact
fields—first name, last name, email, optional company and role, and a bounded
message—without creating an Identity user or requiring a browser session.
Marketing-page content remains in Content/the frontend, while proposals and
engagement delivery remain later Consulting capabilities.

The Gateway requires a canonical random 32-byte base64url `Idempotency-Key`.
The browser should generate one key when the visitor submits the form and keep
that key until it receives a terminal response. PostgreSQL stores only its
SHA-256 digest. A second digest binds that key to the normalized request: an
identical retry returns the original lead, while reusing the key for different
input returns a conflict. Email is not a deduplication key because one person
may make multiple legitimate enquiries.

The public response deliberately contains only the opaque lead UUID, `new`
status, submission time, and replay flag. It never reflects the email, names,
company, role, or message. Logs likewise record only request correlation,
opaque lead ID, and whether the request was replayed.

## Persistence and events

`consulting.leads` stores normalized intake, lifecycle status, current assignee,
optimistic version, digests, and timestamps. Database checks repeat the
application bounds, intake fields and digests cannot be edited, and hard delete
is rejected. Assignment and lifecycle mutations increment the lead version so
two operators cannot silently overwrite one another. Notes are independent
append-only activity and do not invalidate an otherwise current lead version.

The first insert and `consulting.lead.created.v1` outbox event commit in one
transaction. Its bounded payload contains only `leadId` and `submittedAt`; a
notification worker in CON-003 may query the private lead through an in-process
Consulting port. Names, email, company, role, message, and digest values never
enter the outbox.

Redis is not authoritative for capture or idempotency. The shared Gateway rate
limit may use Redis to constrain abuse, while PostgreSQL guarantees durable
receipt, concurrency-safe replay, and atomic event creation.

## Administration and least privilege

All `/v1/admin/consulting/leads` routes require an authenticated browser session
and the unassigned `consulting.lead.manage` permission. No system role receives
that permission through the migration. The list accepts bounded pagination plus
status and assignee filters; the detail view is the only aggregate that returns
the intake together with status history, assignment history, and internal
notes. These private responses are `Cache-Control: no-store`.

An assignee must also hold `consulting.lead.manage`; this prevents a private
enquiry from being assigned to an arbitrary Identity user. Identity remains the
authority for users and permissions. Consulting stores stable user UUIDs as
cross-module references without foreign keys into `auth`, preserving the
modular-monolith extraction boundary.

Assignment changes and lifecycle changes require the lead version last read by
the client and a bounded single-line reason. Each change appends an immutable
history row containing opaque actor and owner identifiers. Internal notes are
bounded, append-only private text and never enter logs or events. HTTP mutation
logs contain only the operation, actor UUID, lead UUID, and request correlation
metadata.

## Lifecycle and disposition

The supported forward pipeline is:

`new -> contacted -> qualified -> proposal_sent -> won`

Active leads can be disposed as `lost` or `spam` at the documented transition
points. A mistaken `lost` lead may be reopened as `contacted`; a mistaken
`spam` classification may be restored to `new`. `won` is terminal because a
future Consulting engagement, not the intake record, will own delivery state.
`closed_at` is present exactly for the terminal dispositions `won`, `lost`, and
`spam`, and is cleared when a permitted disposition is reopened.

Hard deletion remains blocked and all intake/audit data is retained. This is an
explicit interim retention policy, not an assertion that indefinite PII
retention is legally ideal. Kybern must approve a jurisdiction-appropriate
retention interval and any legal-hold/export requirements before an automated
redaction or deletion worker is introduced. Encoding an arbitrary interval in
CON-002 would create a business/legal policy without an owner decision.

Every successful lifecycle transition atomically appends history and enqueues
`consulting.lead.status_changed.v1`. The event contains only `leadId`, `from`,
`to`, and `changedAt`; it excludes intake PII and the operator's free-text
reason. A rejected outbox insert rolls the state and history back together.

## Notification delivery boundary

CON-003 consumes `consulting.lead.created.v1` only in the worker and only when
both a Platform notification sender and a bare internal Consulting mailbox are
configured. If either dependency is absent, the event type is not registered;
the outbox row remains pending with zero attempts instead of being discarded.
Provider implementation and environment wiring remain OPS-007.

The handler validates the exact versioned event before accessing private data,
checks delivery readiness, and then resolves the lead through a Consulting-owned
reader. The event subject and submission time must match the persisted record.
Private intake remains absent from the outbox and operational errors. The final
provider handoff uses the `consulting.lead.received.v1` template with bounded
name, reply-address, organization, role, message-preview, lead-ID, and timestamp
parameters. The preview is UTF-8-safe and capped at 900 bytes.

The provider idempotency key is derived deterministically from the outbox event,
template, and destination. A timeout after provider acceptance can therefore be
retried through the existing bounded outbox policy without producing a second
logical provider delivery when the adapter honors that key. There is no visitor
acknowledgement in this task: V1 notified only the internal mailbox, and adding a
new customer communication requires approved copy, sender identity, and policy.
