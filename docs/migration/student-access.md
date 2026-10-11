# Imported student access and onboarding policy

This is a separately approved, silent rehearsal stage after the paid Academy/
Billing graph import. It is not a new signup flow or a production activation.
CMP, Workforce access, administrator/instructor grants and V1 are unchanged.

## Policy

- Payment evidence and an enrollment do not prove email ownership. New student
  grants require an imported Identity principal that is currently active and
  email-verified. Pending, suspended and otherwise ineligible subjects cannot
  receive a new grant. Use an explicit `hold`, never silently activate them.
- A student role is not a password. An active, verified subject may receive the
  role without a credential, but cannot authenticate until normal password setup
  finishes. Reports count `password_setup_required` versus `existing_password`.
  No credentials, verification timestamps or account statuses are modified.
- The role is `academy.student`. It does not grant access to every course:
  existing Academy enrollment ownership, manual restrictions and installment
  payment locks continue to control course access. A role does not undo a
  suspended/disqualified enrollment or an overdue-payment lock.
- Historical import sends no messages and creates no tokens, sessions or outbox
  events. Do not call the live paid-enrollment event handler with fake events.
- After an explicitly authorized launch, use existing non-enumerating Identity
  email-verification request/confirm endpoints for pending people. Active,
  verified people without a password use password-setup request/confirm; people
  with a retained password may sign in or use normal password reset. The API
  paths are `/v1/auth/email-verification/{request,confirm}`,
  `/v1/auth/password-setup/{request,confirm}`, and
  `/v1/auth/password-reset/{request,confirm}`. Ordinary delivery configuration,
  expiry, rate limits and one-time semantics apply. This increment does not
  implement bulk post-cutover delivery or automatic grants after verification.
  Held subjects require a fresh access review after verification.

## Operator contract

Apply all reversible migrations to an isolated rehearsal target at clean schema
**51**. Migration51 adds `identity.legacy_student_access.apply` without granting
it to any role. It uses the existing immutable Identity role-import receipt table
from migration37; no untracked schema or manual production DB changes are needed.
Both paid-graph and student-access runs now require fresh schema52 approvals.
Old schema50 approvals cannot be silently upgraded.

1. Import Identity and catalogue, then execute the separately approved paid-graph
   import. Student-access apply requires that exact graph run to be completed.
   It rechecks the entire source/review chain, mappings and native target graphs.
2. Review the current `academy.student` role ID and its exact sorted permission
   keys. Review **every selected paid-graph student** as `grant` or `hold` (1–1000
   decisions). Financial holds cannot be promoted into grants here. No omitted
   or duplicate students are accepted.
3. Create `StudentAccessApproval` JSON with the same snapshot, actor, namespace,
   cutoff and target as the paid-graph approval, but a **new run UUID** and scope
   `academy_student_access`. Set version1, batch_size0, reviewed_at,
   apply_approval_sha256 (SHA256 of exact paid-graph approval file bytes), role_id,
   expected_permissions (sorted, explicit array), students and expires_at.
   Expiry must not exceed the paid-graph approval expiry. Each student entry has
   source_student_id and disposition. Sign exact bytes with the same trusted
   Ed25519 key; protect review artifacts and private signing keys.
4. The operator must retain all paid-graph prerequisite permissions **plus**
   `identity.legacy_student_access.apply`. A signature alone is not authority.
5. Execute the compiled operator CLI:

```text
import-v1 apply-student-access ACCESS.json ACCESS_SIGNATURE.base64 \
  APPROVAL.json APPROVAL_SIGNATURE.base64 \
  INTENT.json INTENT_SIGNATURE.base64 \
  ENROLLMENT.json ENROLLMENT_SIGNATURE.base64 \
  PLAN.json PLAN_SIGNATURE.base64 \
  PAYMENT_REVIEW.json PAYMENT_SIGNATURE.base64 EVIDENCE.json \
  TUITION_REVIEW.json TUITION_SIGNATURE.base64
```

Environment is unchanged: read-only frozen `KYBERN_V1_DATABASE_URL`, writable
isolated `KYBERN_IMPORT_DATABASE_URL`, trusted public `KYBERN_IMPORT_REVIEW_KEY`.

## Atomicity, replay and operational safety

The command uses the paid-graph writer's fresh read-only source transaction and
exact graph validation, but cannot create a missing enrollment import. Dedicated
role-write locks serialize competing processes before shared authorization locks.
Current actor authority, student role catalogue, imported accounts, all graphs,
stable synthetic mappings, immutable role receipts and a separate bounded run/
checkpoint/completion commit in one transaction. Grant timestamps are the new
run's actual immutable creation time, never historical backdates.

An all-held run records only its journal and gives no access. Held rows count as
processed non-written rows in the journal's existing replayed_total field;
the public report labels them `held`, not role replays. To change a hold, issue a
new reviewed run. A run cannot be changed in place or renewed with substituted
bytes. A live/unrelated assignment is never adopted as an imported grant.

Exact replay validates original grant provenance while retaining later expiry,
revocation and account suspension. It never recreates or restores access. A new
run cannot bypass that safety by reusing an already imported grant. Changed role
permissions, graph drift, missing mappings or revoked operator authority fail
without a partial commit. Password presence counts are current observations, not
immutable historical evidence; they may change after legitimate setup/recovery.

Only aggregate counts are printed: granted/replayed/held, password setup versus
existing password, target_written and status. No per-person diagnostics or secret
values are emitted. `notifications_sent` and `full_migration_complete` remain
false. Completion of this stage does not complete MIG-003/MIG-004: pending
applications, remaining adapters, destination reconciliation and full rehearsals
remain outstanding. No main local import or production cutover is authorized.
