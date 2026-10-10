# Priority 3 — Remaining product scope

## Delivery order

| ID | Increment | Status |
|---|---|---|
| P3-001 | Personal profile editing in Academy and Admin | DONE — shared API, forms and acceptance complete |
| P3-002 | Graduation, certificates and verification | DONE — certificate API, PDF download, verification and acceptance complete |
| P3-003 | Permission, responsive and error-state coverage | TODO |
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
