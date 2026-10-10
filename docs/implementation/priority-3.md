# Priority 3 — Remaining product scope

## Delivery order

| ID | Increment | Status |
|---|---|---|
| P3-001 | Personal profile editing in Academy and Admin | DONE — shared API, forms and acceptance complete |
| P3-002 | Graduation, certificates and verification | DONE — certificate API, PDF download, verification and acceptance complete |
| P3-003 | Permission, responsive and error-state coverage | DONE — session gate, recovery states and browser coverage complete |
| P3-004 | Separate public website in kybern-web | TODO |

## P3-001 audit — 2026-10-10

- Admin `/account`, learner `/learn/settings`, and instructor
  `/instructor/settings` show read-only sign-in details. No personal editing
  API exists in OpenAPI. `GET /v1/auth/me` returns account/session identity;
  Identity User currently contains email, status and lifecycle timestamps.
- `ApplicationProfile` is Academy-owned and scoped to an application. Its
  first/last names, phone and application answers can only be replaced while
  that application is a draft. It is not a general account profile endpoint.
- Academy reporting and graduation use submitted application-profile names.
  Alumni display names are published graduation snapshots. Account preference
  editing must not rewrite those records as a side effect.
- Content's public portfolio profile is a separate singleton for the public
  website. It must not be reused for individual account settings. Workforce
  explicitly does not own personal student/instructor/alumni profiles.
- The Academy repository AGENTS.md requires confirmation when an API contract
  is absent. Confirmation requested for an Identity-owned, caller-scoped basic
  account profile (first name, last name, display name) shared across apps.
  Product details remain with owning modules. This requires documenting the
  basic account profile addition to the current Identity boundary.
- Email changes require their own verified-address transition and are outside
  the initial proposal. No profile routes, mutable records, generated models,
  migrations or editing UI have been added before contract confirmation.

Priority 2 live-provider checks remain tracked separately in priority-2.md;
Priority 3 does not mark storage/payment acceptance or V1 rehearsal complete.

## P3-001 implementation

The user approved the shared Identity-owned basic account profile contract.
GET/PUT `/v1/auth/profile` use caller-derived regular sessions; PUT requires
CSRF and expected version. Migration 50 adds an optional profile without
backfilling application names. Student/instructor/admin settings include
validation, loading, denied/retry/success states and confirmed discard. Account
menus consume the saved display name through a user-scoped query cache.
Email changes and product-specific profiles are separate scopes.

V1 exact apply target advances to 50, requiring renewed approval signatures.
The migration runs no import or email delivery. Acceptance completed: full backend race/PostgreSQL suite, HTTP ownership/CSRF
checks, validation/concurrency tests, migration up/down and V1 regressions passed.
Saved-profile downgrade preservation and first-login gates passed. Academy has
161 passing tests; Admin has 43. Both passed typecheck, lint and production
webpack builds (Admin retains 114 existing lint warnings, zero errors). Backend
vet/build and API compatibility passed. Local migration 50 is clean; Gateway
was refreshed and anonymous profile reads return 401. No real account names,
application records, live emails, payments, S3 objects or V1 imports were changed.

Next increment: P3-002 — audit and complete graduation/certificates.

## P3-002 implementation — 2026-10-10

The user approved the missing certificate contract. Three read-only endpoints
provide a caller-owned enrollment certificate, a private PDF download, and
public verification by certificate ID. The certificate ID is the existing
immutable graduation ID; name/course/date use the stored graduation and alumni
snapshot, regardless of alumni publication. No mutable account names or live
course names are substituted. Existing approved graduations are immediately
supported; no new migration, backfill, payment, email or S3 object is created.
The V1 exact apply target remains 50. This does not complete the V1 rehearsal.

Verification discloses exactly certificate ID, graduate name, course name and
award date. There is no search/list endpoint. Private reads use regular session
middleware and owner-filtered queries; other learners and unapproved enrollments
return 404. All responses are no-store. Certificate PDFs embed DejaVu Sans
Condensed with its redistribution license; unsupported font glyphs fail safely
instead of silently replacing a learner's name. The certificate is a completion
award, not a digital signature. Revocation/reissue and external accreditation
are not defined by this increment.

Learner graduation now shows a real certificate preview, PDF download and
public verification link. Verification has noindex metadata, loading, unknown
ID and retry states. The graduation loading-time missing-enrollment crash is
fixed. Admin's existing contracted graduation queue now has explicit error/
permission states, pagination and a focus-contained native decision dialog;
product copy describes the outcome without implementation terminology. This
adds no assignment grading, lab or discussion responsibilities to Admin.

P3-002 acceptance: focused HTTP/service/PostgreSQL checks passed, including
owner isolation, no award before approval, snapshot stability after account
editing and alumni unpublication, and the four-field public response. Full
backend race/PostgreSQL regressions passed, including migration and V1 checks;
final certificate checks passed after the font change. Vet/build and API
compatibility passed. Academy has 167 passing tests, Admin 43. Both passed
TypeScript and webpack production builds; Academy lint has no errors/warnings,
Admin lint has 107 existing warnings and zero errors. A synthetic certificate
was rendered and visually checked with accented Yoruba text. No real awards,
users, live email, payments or storage objects were changed. Redis-specific
acceptance is not claimed without TEST_REDIS_URL.

Next increment: P3-003 — remaining permission, responsive and error states.

## P3-003 implementation — 2026-10-10

The user approved the missing server-backed first-login flag and route gate.
GET `/v1/auth/me` now includes `mustChangePassword`; Identity also propagates
that durable credential policy to Gateway session verification. Restricted
sessions receive 403 `PASSWORD_CHANGE_REQUIRED` on protected product reads and
mutations. Current-user inspection, refresh, logout and first-password
replacement remain available with existing CSRF/origin validation. The flag is
read from PostgreSQL, never granted or removed by browser storage. No migration
is required; the canonical V1 apply target stays 50.

Academy and Admin derive their first-login redirects from the server session
response, including a fresh browser load. Academy pauses enrollment/curriculum
and notification reads while restricted. Sign-out remains available on password
setup. Account changes and expired sessions remove all product query data while
preserving the active auth observer, so the UI immediately reflects sign-out.
A failed session lookup stays retryable instead of pretending the user logged
out. Progress no longer dereferences an enrollment during initial loading.

Admin main-query failures now show explicit permission/retry states in course,
curriculum, delivery, conduct, alumni, portfolio, project, blog, moderation and
consulting workspaces. Instructor overview reports use the same recovery model;
permission copy no longer assumes every caller is a learner. Both apps have
route-error/not-found/global recovery and focus-visible styles. Mobile drawers
make the background inert, trap focus, support Escape, restore focus, and adapt
to desktop resize. Reduced-motion preferences are respected. Existing browser
tests now read test credentials from environment variables.

Acceptance: Academy 178 unit tests and Admin 49 passed. Both passed typecheck,
lint and production webpack builds. Academy lint is clean; Admin retains 105
warnings and zero errors. Full Go regressions passed; focused Identity/Gateway
race tests with isolated PostgreSQL fixtures passed. Chromium passed 22
synthetic checks: learner cold-load layouts at 320/768/1440px, session recovery,
instructor/Admin mobile navigation, 14 Admin read-workspace permission failures,
and fresh-browser first-login redirects in both apps with zero product reads.
This is the recorded coverage matrix, not a claim that every possible viewport
or failure combination was exercised. No real accounts, emails, payments,
certificates, S3 objects or V1 imports were changed. Local API and Academy
servers were refreshed for review.

Next increment: P3-004 — separate public website in kybern-web. Provider
acceptance and V1 rehearsal remain tracked independently.
