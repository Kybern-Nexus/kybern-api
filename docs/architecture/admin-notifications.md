# Admin operational inbox

Admin owns `admin.notifications` and personal read state. The orchestration
adapter resolves Identity recipients; Admin never reads Academy, Workforce,
Consulting or Identity tables directly. The worker consumes committed outbox
events, so failed source transactions cannot publish a notice.

## Contract and permissions

- `GET /v1/admin/notifications`: `category`, `unreadOnly`, `limit`, `offset`.
- `GET /v1/admin/notifications/unread-count`.
- `POST /v1/admin/notifications/{notificationID}/read`.
- `POST /v1/admin/notifications/read-all`.

All require a verified session and `admin.notification.read`. Both POST routes
also require the trusted browser origin and session-bound CSRF token. The
recipient always comes from the session, never a supplied user ID. Responses
are private/no-store and contain only fixed kinds, categories, stable subject
IDs and timestamps. Clients own the copy and allowlisted workspace links.

Delivery requires an active Identity user, no mandatory password-change gate,
and current grants for both inbox entry and the relevant operation. The same
operation permission is rechecked for history, unread counts and read mutations.
Revocation hides old notices immediately; there is no permission bypass through
notification history. Regranting access can reveal retained history again.

## Event coverage

| Event | Operation permission | Destination |
|---|---|---|
| Academy curriculum submitted | `academy.curriculum.review` | Curriculum reviews |
| Academy session rescheduled or cancelled | `academy.course.administer` | Live sessions |
| Successful instructor invitation acceptance | `academy.instructor.administer` | Instructors |
| Workforce member status changed | `workforce.member.manage` | Workforce directory |
| Consulting lead created | `consulting.lead.manage` | Consulting leads |

Identity acceptance resolves the invitation's role to `academy.instructor`;
other security audit events are acknowledged without a notification. Security
payloads, IPs, passwords, email addresses and session metadata are not copied
into the inbox. Administrators do not receive teaching/assessment events for
assignments, grades, labs or discussions. Self-initiated operational changes
are omitted; invitation acceptance still notifies the inviting administrator.

The existing Academy projector is composed with admin delivery for shared
session events. When configured, Consulting email delivery and admin in-app
delivery must both succeed before the event is acknowledged. With no Consulting
email recipient configured, in-app delivery is independent and the event is
acknowledged; enabling email later does not replay already acknowledged leads.
Paid enrollment retains its existing wait-for-email acknowledgement policy.

Notices expire after 180 days and are excluded from history/counts at expiry.
Physical deletion is a separate retention operation. Uniqueness on event,
recipient, kind and subject makes projection retries idempotent. Read timestamps
are immutable once set. Fixed content is protected by a database trigger.
Pagination is newest first with ID as a deterministic tie breaker. The inbox
and shared top-bar badge refresh every 60 seconds and on focus; read actions
invalidate both immediately after server success. This is polling, not push.

## Migration and operation

Migration 49 creates the inbox and grants its entry permission to
`platform.admin`. Deploy migration before the new Gateway and worker; restart
both applications to load the new route/projection registrations. Pending
supported outbox events can generate retained notices on processing. Previously
acknowledged events are not backfilled. No synthetic notifications are inserted
into the development or production inbox as part of this implementation.

The exact V1 Academy rehearsal/apply target is now clean schema 50 after the account profile migration. Older
approvals require renewed review/signatures. No V1 import or email replay is
performed by this migration. Notification history is a V2 operational stream,
not a substitute for imported V1 evidence.
