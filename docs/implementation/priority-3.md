# Priority 3 — Remaining product scope

## Delivery order

| ID | Increment | Status |
|---|---|---|
| P3-001 | Personal profile editing in Academy and Admin | DONE — shared API, forms and acceptance complete |
| P3-002 | Graduation, certificates and verification | TODO — audit implementation and contract before delivery |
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
