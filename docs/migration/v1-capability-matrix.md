# V1 to V2 Capability Matrix

## Purpose

This document establishes capability ownership for the implemented V1 platform.
The pinned source inventory and complete field-level rules are defined in the
[V1-to-V2 field mapping contract](v1-to-v2-field-mapping.md) and its
[machine-readable field map](v1-to-v2-field-map.tsv). Migration code must use
those reviewed rules rather than infer transformations from this summary.

| V1 capability | V2 owner | Migration note |
|---|---|---|
| Admin users and invitations | Identity | Convert integer IDs to UUIDs and retain a legacy mapping |
| Kybern staff relationships and business-arm participation | Workforce | Do not infer employment from a V1 admin or instructor role. Import only from a reviewed workforce roster that maps each retained Identity UUID to an explicit employee/contractor relationship, lifecycle status, business arm, and trustworthy effective dates; record unresolved people for manual decision instead of guessing |
| Students and student login | Identity + Academy | Create one identity and one Academy enrollment/profile |
| Admin/student refresh tokens | Identity | Do not migrate active sessions; require V2 sign-in |
| Password hashes | Identity | Accept bcrypt temporarily and rehash to Argon2id after login |
| Cohort applications | Academy | Preserve course/applicant references; map paid applications to confirmed reservations and unpaid applications to expired or renewed payment windows without inventing admin approval |
| Cohorts | Academy | Convert IDs while retaining legacy mapping |
| Curriculum weeks and materials | Academy | Preserve cohort and week ordering |
| Assignments and grading | Academy | Preserve files, comments, score, status, and feedback |
| Class sessions | Academy | Preserve meeting, recording, lifecycle, and cohort ownership |
| Attendance | Academy | Preserve session/student uniqueness |
| Break-It Labs | Academy | Preserve course-scoped challenge state and a closed public winner showcase; replace public active solutions, mutable submissions, and winner toggles with immutable revisions, reviews, and awards (ACY-005) |
| Discussion threads and replies | Academy | Re-scope global V1 threads to an explicit course; preserve authorship and safe media metadata, migrate reactions to idempotent closed-set rows, translate text mentions to validated Identity IDs where unambiguous, and convert mutable endorsements/deletes to immutable awards and soft moderation (ACY-006) |
| Notifications | Academy/Platform | Preserve unread state; delivery history requires separate review |
| Student billing | Billing | Replace V1's hard-coded initial amount, 30-day schedule, mutable balance, and single mixed lock/status field with course-configured terms, one immutable obligation, cumulative installments, retained payment-lock history, and an ownership-checked learner projection (ACY-008) |
| Payment history | Billing | Reconcile by gateway reference, amount, currency, and status; import manual settlements with stable external idempotency references and recorder evidence, never as direct balance updates (ACY-008) |
| Waitlist transactions | Billing | Attach to Academy waitlist records |
| Paystack webhook processing | Billing | Add receipt deduplication and idempotent processing |
| Capstones and graduation | Academy | Re-scope V1's one-capstone-per-global-student record to one capstone per exact enrollment; import every submitted snapshot and status/feedback transition as immutable revisions and reviews, then map approved capstones to immutable enrollment graduations (ACY-010) |
| Alumni profiles | Academy | Preserve public slugs where collision-free and media references, snapshot only curated display/course/cohort/capstone fields, and translate V1 deletes into audited unpublished state (ACY-010) |
| Student disciplinary state | Academy | Preserve warnings, locks, status, and reasons |
| Academy administration reports | Academy | Recompute course/enrollment projections from normalized V2 state; do not migrate cached V1 totals, infer absences from missing joins, or query Billing/Identity tables from Academy. Financial totals require a separate cross-domain Admin projection (ACY-011) |
| Contacts | Consulting | Convert to leads without losing original message data |
| Public profile | Content | Preserve explicitly public biography/contact values, normalize ordered experience, education, certifications, and skills, and do not infer privacy from V1 field names (CNT-001) |
| Projects | Content | Preserve stable slugs, safe HTTPS links, tags, ordering, and featured intent; translate V1 hard deletes to durable unpublished state and leave Tailwind/presentation classes in the frontend (CNT-001) |
| Blog metrics and comments | Content | Register only known MDX slugs; import V1 aggregate views/likes as reconciled baselines, then use digest-backed daily view and idempotent-like receipts for new traffic. Preserve comment text/authorship where available as immutable revision 1, map approved visibility explicitly, and create moderation evidence for hidden/rejected records. Do not copy raw visitor credentials, V1's arbitrary-slug metric rows, blind like increments, mutable comment rows, or hard-delete behavior (CNT-002) |
| Contact and consulting enquiries | Consulting | Preserve V1 first/last name, email, optional company/role, message, and original submission time where trustworthy. New V2 capture uses hashed request idempotency, strict bounds, atomic outbox creation, non-PII responses/logs/events, and durable immutable intake; do not copy V1 notification side effects or infer duplicate leads from matching email (CON-001) |
| Audit logs | Admin/Platform | Historical import retention policy requires approval |
| S3 media keys | Owning domain through Platform media port | Preserve object keys or create an explicit copy manifest |
| Resend notifications | Platform adapter | Replace with selected V2 email provider adapter |
| Telegram cohort messages | Platform adapter | Preserve cohort routing configuration |
| GitHub project statistics | Content adapter | Public-only integration; Guardrail remains independent |

## Required Migration Controls

- A `legacy_id_map` recording V1 entity type, V1 ID, and V2 UUID
- Repeatable migration scripts
- Sanitized rehearsal snapshots
- Row-count and relationship validation
- Financial reconciliation reports
- Media manifest validation
- A reviewed Workforce roster with source evidence, explicit relationship and
  arm mappings, effective dates, and reconciliation against retained Identity
  UUIDs; no role-name inference
- Explicit cutover and rollback runbooks
- At least two full migration rehearsals

## Excluded Systems

CMP and Guardrail have no V1-to-V2 data migration in this platform project.
