# Priority 2: core product acceptance

Priority 1 is complete on merged API `b851d06`, admin `85558b8`, and Academy
`ac08275`. The application baseline uses canonical migrations through 47.

## 1. Admin reporting — completed, 2026-10-10

- Reports retain the API envelope and paginate the course table using `meta.total`,
  `limit`, and `offset`. Totals apply to the full dataset, not the displayed page.
- Cohort course links open the exact course report. Snapshot times are displayed
  in WAT on overview, course, roster, and enrollment reports.
- Protected reports wait for authentication. Failures and permission denials do
  not render successful zero totals, including on the admin home dashboard.
- Assessment counts remain read-only. Missing recorded joins do not establish
  absence, and payment restrictions are not financial totals.
- Backend acceptance covers deterministic page ordering, full-data totals, cohort
  filters, enrollment status filters, empty pages, missing courses, missing
  profiles, admin/instructor scope, and exclusion of sensitive applicant data.
- Admin unit/component tests: 19 passed, including six new reporting scenarios.
  TypeScript, production webpack build, and lint passed (zero lint errors;
  existing unused-code warnings remain).
- Backend reporting/domain race tests and reporting PostgreSQL/HTTP acceptance
  passed against isolated test databases. No production records were changed.
- API contract and migration sequence are unchanged; regeneration of API types
  is not required for this increment.

## 2. Instructor lifecycle acceptance — completed, 2026-10-10

- PostgreSQL acceptance now covers assistant assignment/removal, required lead
  handover, stale handover conflicts, self-removal protection, and access
  revocation. Revocation retains the Identity account, unrelated roles,
  curriculum, and archived assignment history. Independent teaching authority
  from another role blocks removal rather than falsely reporting it complete.
- Concurrent revocations produce one successful change and one conflict, with
  one success audit. Handover locks both instructor accounts in stable UUID
  order so replacement eligibility cannot change concurrently through this
  administration workflow. A deterministic PostgreSQL lock check covers this.
- Migration 48 grants the standard instructor role `academy.reporting.read`.
  Exact-course assignment checks still constrain instructor reports; no global
  reporting access is granted. Apply, rollback, and reapply are verified.
  The local development database is now clean at schema 48.
- The V1 apply target pin advances to 48. Schema-47 approvals must be reviewed
  and signed again. No V1 import or production data change was performed.
- Existing Identity HTTP acceptance passed for invitation issue/acceptance,
  token reuse rejection, first login, required password change, session
  termination, and sign-in with the permanent password. Captured email delivery
  in these tests does not establish live provider delivery; that is increment 3.
- Academy invitation links now hydrate consistently and remove the token from
  the URL after capture. Tokens stay in the mounted screen's memory, are cleared
  on success, and survive a transport retry; they are not stored in browser
  storage. Five new component tests cover these states. Four new first-login
  tests cover validation, session restoration, failure recovery, and fresh sign-in.
- Admin directory reads wait for authentication. Five new component tests cover
  assignment confirmation, meaningful audit reasons, lead/self-removal guards,
  and conflict recovery. Copy no longer suggests that inviting an existing
  account restores instructor access: the invitation contract rejects existing
  active accounts. A dedicated access-restoration workflow remains outside this
  lifecycle-removal increment.
- Full backend race suite passed with PostgreSQL acceptance enabled, including
  migration and V1 import regression checks. Go vet/build, formatting, and API
  compatibility passed. The API contract did not change, so generated frontend
  schemas remain current.
- Admin: 24 tests passed; typecheck, lint (zero errors, 114 existing warnings),
  and production webpack build passed. Academy: 128 tests passed; typecheck,
  lint, and production webpack build passed.

## 3. Workforce invitation delivery and auth-email routing — completed, 2026-10-10

- Gateway Workforce invitations now use the configured Identity notification
  adapter instead of an unconditionally disabled delivery port. Readiness is
  checked before invitation issuance. Disabled delivery still fails closed.
- Invitation purpose selects the frontend: administrators use admin,
  instructors use Academy, and staff use admin's public
  `/accept-staff-invitation`. The staff page calls the Workforce acceptance
  endpoint, activates the working relationship, and explains that application
  access must be granted separately. First login still requires changing the
  initial password. No admin role is granted by staff acceptance.
- Password reset, setup, and verification use the requesting Origin only when
  it exactly matches a configured app origin; other origins use the configured
  generic fallback. Applicant and enrollment links always use Academy.
- Enabled gateway/worker configuration requires explicit admin and Academy
  base URLs. Both were added to the ignored local development environment;
  deployed configurations need the corresponding variables before restart.
  No sender credentials are changed or checked into the repository.
- Invitation emails show the actual issued expiry instead of a hardcoded
  seven-day claim. Action tokens remain fragment-only and are scrubbed by the
  acceptance page; they do not enter browser storage or HTTP response bodies.
- Real adapter/synthetic-provider PostgreSQL acceptance passed for Workforce
  issuance, provider failure, reissue, acceptance/replay, and relationship/access
  lifecycle. Routing tests cover all supported authentication purposes, both
  frontend origins, and hostile-origin fallback. Offline preflight creates no
  invitation. These tests send no real emails.
- Admin: 27 tests passed; typecheck, lint (zero errors, 114 existing warnings),
  and production webpack build passed. Backend full race/PostgreSQL, vet/build,
  formatting, and API compatibility checks passed. No schema or OpenAPI change
  is required; generated API types remain current.
- Live development acceptance completed: the user confirmed receipt and setup
  after the approved employee invitation was accepted by Resend. Read-only
  database verification confirmed the invitation was consumed, email verified,
  Identity account and employee relationship active, and first-login password
  change completed with sign-in recorded. The Workforce role is present and no
  platform administrator role was granted. No recipient address or secret is
  recorded here. This validates the local development journey; production
  provider/domain deployment and migration cutover remain separate.

## 4. Paid admissions to learner access — completed, 2026-10-10

- Paid-enrollment HTTP/PostgreSQL acceptance now passes the enrollment email
  through the Resend adapter and a synthetic HTTP provider. It checks the
  Academy setup URL, recipient, fragment-only token, and then uses that token
  for password setup, fresh sign-in, and authorized learner course access.
  Existing acceptance also covers signed payment webhooks, duplicate events,
  server pricing, worker retry, revocation of failed setup tokens, setup replay
  rejection, and financial/enrollment durability.
- Payment-return UI derives status from application progress. A provider return
  is not payment confirmation, a confirmed seat with a pending enrollment is
  provisioning, and only an active enrollment renders the active success state.
  Preview outcome buttons and the unsupported full-payment selector are removed.
- Checkout initialization waits for matching applicant/course progress and a
  payable state with a held seat. Returning from checkout or already-confirmed enrollment never
  initializes another checkout. Errors, expired application sessions, mismatched
  links, reservation renewal/capacity failures, and provisioning all have
  explicit recovery actions. Automatic confirmation polling stops after two
  minutes, with manual checks still available.
- Academy now implements `/password-setup` using the existing non-enumerating
  request endpoint. Login and enrollment confirmation link to it. The request
  does not create an account or grant enrollment. Success requires a new sign-in
  before entering the learner workspace.
- Password setup follows the API's 15–1,024-character contract, accepts long
  passphrases without invented complexity requirements, and captures/scrubs
  action links consistently during hydration. A queued hash event no longer
  clears a captured token after URL scrubbing; transport retries retain it,
  and successful setup clears token/password fields.
- Academy: 140 tests passed, including 12 new payment/setup recovery scenarios;
  typecheck, lint, and production webpack build passed. Full backend race tests
  with PostgreSQL, vet/build, formatting, and API compatibility passed.
- No OpenAPI or database migration changes. No real payment, live Paystack
  settlement, production enrollment, or bulk migration email was performed.
  Live payment-provider deployment acceptance remains separate from these
  isolated application checks.

## Remaining increments

5. Assignment upload and document preview before/after submission.
6. Admin notifications with real backend delivery and read state.

Items 5–6 are pending; the existing screens alone do not establish acceptance.
