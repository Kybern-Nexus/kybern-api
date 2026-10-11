# Atomic Academy / Billing rehearsal import

`import-v1 apply-academy-enrollments` takes the same arguments as
`validate-academy-apply-approval`; see [approval contract](academy-apply-approval.md).
The new command **writes**; validation and preview commands remain read-only.

## Operator conditions

- Use a trusted, frozen V1 snapshot at clean schema 32, never a changing live V1
  database. V1 connections are repeatable-read and read-only; this command does
  not freeze production or independently authenticate provider exports.
- Set `KYBERN_V1_DATABASE_URL` to that source, `KYBERN_IMPORT_DATABASE_URL` to a
  writable isolated rehearsal target at clean schema **52**, and
  `KYBERN_IMPORT_REVIEW_KEY` to the trusted base64 Ed25519 public key.
- Import Identity and the approved catalogue first. Supply the complete fresh
  lifecycle/financial/fee/tuition review chain and separately signed apply
  approval. The actor must currently hold `academy.legacy_enrollment.apply`
  plus prerequisite Identity, Academy and Billing permissions.
  Approvals must be freshly signed for schema 52; schema-44/47/50/51 approvals are not
  silently upgraded. The original dedicated permission migration remains 44.
- Select 1–1000 full-payment or initial-installment-confirmed student graphs.
  Other reviewed students remain held. This is one atomic transaction, not a
  batching API; more than 1000 selected graphs fails before target writes.
- Review and back up the rehearsal target. Do not grant migration permissions
  to ordinary learners or treat signatures as durable access tokens.

## Transaction and replay

Financial and enrollment source hashes are checked in **one** pinned source
snapshot. Native graphs repeat financial domain validation. Bounded target locks
stabilize current Identity authority, Billing/Academy tables and legacy mappings.
Imported Identity/catalogue provenance, reviewed catalogue price, uniqueness,
current held seats and cohort capacity are checked under these locks.

Applications, profiles, enrollments, payments, successful transactions,
allocations, receipts and applicable installment schedules/payment locks are
inserted silently. Domain-owned immutable proof digests, stable synthetic mappings
and immutable run/checkpoint/completion records commit together. Any failure
rolls everything back, including Billing writes preceding an Academy failure.
No historical reservation or payment event is fabricated.

Historical receipt dates are preserved. Reissues use the immutable run's actual
initial creation time, never a backdated date or a later replay time. The approval
hash binds exact run intent; regenerated approvals cannot replace existing runs.
Replay checks mappings and exact original domain graphs/proof digests. Missing
or subsequently edited rows cause a conflict; nothing is overwritten, restored,
reissued or reactivated. Concurrent identical commands yield one import and one
verified replay. Expired/revoked authority blocks both paths.

## Output and unfinished work

Reports expose aggregate counts and an operator run ID only. Success reports
`academy_enrollments_imported` or `academy_enrollments_replayed`, selected/held
and imported/replayed counts. `target_written` is true only on initial commit.
Errors are redacted and exits nonzero. Failure leaves no partial checkpoint.

**This is not complete migration or financial reconciliation.** No student role
grant, password setup, email/outbox event, pending/unpaid application import,
waitlist-only import, media/session/assignment adapter, production freeze or
cutover is added. Exact graph comparison is not full source-to-target financial
reconciliation. MIG-003/MIG-004 stay In Progress pending these remaining stages
and full rehearsals. No main local DB migration, V1 code, HTTP or frontend change.

Student grants are now available only through the separate
[student-access command and policy](student-access.md), never this paid-graph
command. Historical verification evidence above remains specific to PR #211.
