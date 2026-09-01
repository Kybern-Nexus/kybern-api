# Content Models

## Boundary

Content owns the dynamic public portfolio profile, its ordered professional
sections, and project/case-study metadata. It does not own Identity users,
frontend presentation, Academy alumni, blog source files, CMP, or Guardrail.
The `created_by_user_id` and `updated_by_user_id` values are stable cross-module
references with no foreign keys into `auth`; authorization is performed through
the Identity service boundary.

## Public Profile

`content.public_profiles` is a deliberate singleton. Profile replacement writes
the root and normalized experience, education, certification, and skill rows in
one transaction. Child `position` values preserve the administrator's exact
ordering. Replacement uses an optimistic `version`; zero is accepted only for
initial creation and stale versions fail without partially replacing sections.

Every field returned by `GET /v1/content/profile` is public by design. This
includes `publicEmail`, `phone`, and `whatsappNumber`; deployments must not place
private contact values in these fields. Administrative reads add stable IDs,
actor references, timestamps, and the current version. Content never resolves
those actor IDs by querying Identity storage.

## Projects

Projects have a stable UUID and unique stable slug. New records start as
`draft`; publication moves a draft or `unpublished` record to `published`, and
unpublication hides it without deleting history. Published records cannot be
edited: an administrator must unpublish, edit with the current version, and
publish again. This makes every public change an explicit lifecycle decision.

Public reads select only `published` records. Lists are deterministic by
featured status, display order, publication time, and UUID. Administrative
lists may filter across all states. Destructive project deletion is rejected by
PostgreSQL. URLs must be HTTPS and must not contain embedded credentials; tags
are bounded and case-insensitively unique at the service boundary. Project
create, update, publish, and unpublish invalidate the shared project generation
after the database transaction commits; profile replacement does the same for
the profile generation.

The publication update and `content.project.published.v1` outbox insert commit
in one database transaction. The event carries the project ID, slug, version,
and publication time; it excludes profile contacts, free-form project content,
and audit actor data.

## Authorization and Edge Policy

All administration operations require an authenticated Gateway session and the
`content.manage` Identity permission. Mutations additionally require the
session-bound CSRF token and an allowed browser origin. Public reads require no
session. Successful profile, project-list, and project-detail reads return a
strong SHA-256 `ETag`, a bounded public `Cache-Control` policy, and a
privacy-safe `Cache-Status`; matching `If-None-Match` requests return a bodyless
HTTP 304. Errors and every administration response remain `no-store`.

Redis stores only the exact successful JSON envelope for those three routes.
Keys contain a SHA-256 digest of a canonical route key rather than slugs or
query input. Profile and project generations are shared by all Gateway
instances: a committed mutation increments its generation, making older values
unreachable immediately without wildcard scans. A Lua compare before each
write prevents an in-flight stale read from repopulating an invalidated
generation, while bounded TTLs remove unreachable entries. PostgreSQL remains
authoritative. Redis read, write, or invalidation errors fail open and emit only
the cache group and error; successful database reads and mutations still
complete. When Redis is disabled, ETags and conditional requests still work,
but each request resolves through PostgreSQL.

## Migration and Extraction

Migration `000026_content_profile_projects` creates the permission catalogue
entry and Content-owned tables, constraints, indexes, and delete guard. Its
rollback removes only CNT-001 storage and the unassigned permission entry.
If a role still holds that permission, its Identity foreign key deliberately
blocks rollback until the grant is handled explicitly.
Content repositories depend on the shared database transaction port and outbox
port, preserving a future service-extraction seam without cross-schema joins.

## Blog Engagement

The frontend remains the source of MDX bodies. Content registers only a stable
post UUID, slug, title, and `draft`/`published`/`unpublished` lifecycle in
`content.blog_posts`. Metrics, comments, and likes resolve that manifest first,
so an arbitrary URL slug cannot create database state. Unpublishing a post
hides all of its engagement endpoints without deleting history.

The browser generates a canonical 32-byte base64url visitor credential and
sends it through `X-Content-Visitor`. The Gateway parses it and Content stores
only its SHA-256 digest; the raw value is never persisted, returned, or logged.
Views are idempotent per post, visitor, and UTC day. Post and comment likes are
set/clear operations backed by unique receipt rows, so retries cannot inflate
counters. PostgreSQL is authoritative. These visitor-specific metrics are
deliberately excluded from shared caching.

Comments support guests and authenticated users, but exactly one ownership
form is stored. Guest ownership is the visitor digest and authenticated
ownership is the stable user UUID. Replies must reference a public comment on
the same post and are bounded to depth three. Public projections expose neither
ownership form.

Every edit creates an immutable revision and returns the current comment to
`pending`. If an older revision was approved, it remains the public projection
until the new revision is approved. Moderators with the dedicated
`content.comment.moderate` permission may approve or reject the current
revision and hide or restore an approved public projection. Every decision is
immutable, records the actor and reason, and uses optimistic versions. Public
reads select only the approved revision pointer and exclude hidden rows.

Guest comment mutations are anonymous only when no session cookie is present.
If a cookie is present, the Gateway requires a valid session, trusted Origin,
and session-bound CSRF token; malformed or expired credentials never silently
downgrade to guest access. All blog responses remain `no-store`: metrics and
comments contain visitor-specific `liked` state, and the remaining routes are
mutations or private administration surfaces.

Migration `000027_content_blog_engagement` owns the post manifest, metrics,
visitor receipts, comments, immutable revisions, immutable moderation records,
likes, indexes, triggers, and the unassigned moderation permission. It adds no
foreign key from Content to Identity and rolls back only CNT-002 state.
