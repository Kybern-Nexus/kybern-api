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

## Remaining increments

2. Instructor lifecycle acceptance: invitation, first login, staffing changes,
   lead handover, removal, access revocation, audit/history preservation.
3. Workforce invitation delivery and authentication-email routing.
4. Paid admissions to confirmed payment, password setup, and learner access.
5. Assignment upload and document preview before/after submission.
6. Admin notifications with real backend delivery and read state.

Items 2–6 are pending; the existing screens alone do not establish acceptance.
