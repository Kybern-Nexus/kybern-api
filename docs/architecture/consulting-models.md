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

`consulting.leads` stores normalized intake, the initial lifecycle status,
optimistic version, digests, and timestamps. Database checks repeat the
application bounds, intake fields and digests cannot be edited, and hard delete
is rejected. CON-002 will add permission-checked status, assignment, notes, and
retention/disposition policy without rewriting the submitted enquiry.

The first insert and `consulting.lead.created.v1` outbox event commit in one
transaction. Its bounded payload contains only `leadId` and `submittedAt`; a
notification worker in CON-003 may query the private lead through an in-process
Consulting port. Names, email, company, role, message, and digest values never
enter the outbox.

Redis is not authoritative for capture or idempotency. The shared Gateway rate
limit may use Redis to constrain abuse, while PostgreSQL guarantees durable
receipt, concurrency-safe replay, and atomic event creation.
