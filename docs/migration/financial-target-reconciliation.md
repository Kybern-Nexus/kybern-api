# Read-only Billing target reconciliation

```sh
go run ./cmd/import-v1 reconcile-financial-target \
  APPLY_APPROVAL.json APPLY_APPROVAL_SIGNATURE.base64 \
  INTENT.json INTENT_SIGNATURE.base64 \
  ENROLLMENT.json ENROLLMENT_SIGNATURE.base64 \
  PLAN.json PLAN_SIGNATURE.base64 \
  PAYMENT_REVIEW.json PAYMENT_SIGNATURE.base64 EVIDENCE.json \
  TUITION_REVIEW.json TUITION_SIGNATURE.base64
```

This MIG-004 increment compares a completed `academy_enrollment_apply` run's
native Billing payment graphs with the same signed financial write intent,
payment evidence, tuition, allocation, installment and receipt decisions that
authorized the import. It also verifies the separate signed Academy apply
approval, whose digest is bound to the immutable import journal. The command
rechecks current review expiry/authority and
the pinned V1 financial/enrollment snapshots. It requires the exact completed
import journal and matching legacy-ID mappings; a matching row without that
provenance is not adopted.

It also compares the exact count of all legacy-ID mappings created by this
financial import run with the mappings derived from every signed projection.
An additional mapping from an unreviewed source row fails closed even if every
expected payment graph still matches. The report includes expected and observed
aggregate mapping counts; it never adopts, deletes, or repairs mappings.

Financial and enrollment extraction share one source read-only repeatable-read
transaction, so both signed hashes describe the same database snapshot. A
concurrent V1 commit after that snapshot is established cannot make the report
combine old financial values with newer enrollment values. Changes already
visible when the snapshot begins still fail the signed hash checks. Operators
must continue using a frozen, reviewed V1 copy for cutover; snapshot consistency
does not freeze production or certify its current state.

The target uses its own read-only repeatable-read transaction. The report gives
aggregate matching, missing and conflicting graph/entity counts for payments,
transactions, allocations, receipts, installment plans and installments. A
conflict is conservatively counted for every entity in the affected graph; the
report does not expose identifiers, provider references, emails, evidence or
receipt numbers. It includes the verified financial and enrollment snapshot
checksums and the immutable run ID for evidence binding. Reissued receipt timestamps are reconstructed from the
immutable import-run creation time. The command never repairs data, writes
receipts, retries an import, grants access, or produces events.

The same target transaction also compares each selected student's linked
Academy application, profile, enrollment and immutable settlement proof using
the domain-owned inspectors. Installment imports include the reviewed initial
payment-lock state. Receipt-reissue proof uses the actual immutable import-run
time. The report exposes aggregate compared, matching, missing and conflicting
Academy graph counts plus `academy_target_compared`. `target_compared` requires
both Academy and Billing graphs to match. If Billing matches but Academy
differs, status is `academy_target_discrepancies`; the existing success status
`billing_target_graphs_match` is retained for compatible operator output.
Billing amount coverage flags continue to describe Billing amounts alone.
Later learner edits or enrollment lifecycle changes are reported as drift;
the reconciliation never restores the imported state.

The report also accounts for all source payment-ledger rows using aggregate
dispositions: reviewed same-payment aliases, duplicate rows held, plan-held
allocations, student-write-held rows and rows proposed for import. It reports
how many proposed rows were compared with the target and how many source rows
were not compared. The coverage-valid flag means only that these row counts
partition the pinned source ledger and agree with the import comparison scope;
it does not turn held rows into imports or imply their target counterpart
should exist. This section contains counts only, never source IDs.

The report includes exact integer-kobo amount totals for student and waitlist
ledgers, the raw source payment total, same-payment alias value removed from the
economic total, each held/proposed bucket, and the value represented by
same-run V2 transaction graphs that matched exactly. `source_amounts_accounted`
means the adjusted source amount partitions exactly into held and proposed
amounts. `target_amount_coverage_valid` means every proposed amount is covered
by exact-matching target graphs; it is false if any proposed graph is missing or
conflicting. These are payment-ledger amount controls only—not an assertion of
external authenticity or complete reconciliation of all V1 financial entities.

## Fee and net amount controls

The same report includes exact integer-kobo fee and gross-minus-fee totals from
the selected signed evidence, partitioned into plan-held, student-write-held and
proposed-for-import buckets. `reviewed_fee_gross_amount_minor` equals
`reviewed_fee_amount_minor + reviewed_net_amount_minor`. The reviewed fee and
net totals each equal their respective three disposition buckets. These are
payment collections, not tuition discounts: fees do not reduce a student's
allocation or amount paid.

`evidence_fee_rows_reviewed` counts explicit fees (including reviewed zero);
`evidence_fee_rows_unknown` counts selected evidence rows without a fee. Unknown
fees contribute neither fee nor net amounts and are never inferred as zero.
These counts exclude same-payment aliases and unresolved duplicate holds,
which have no selected evidence rows. `source_fee_coverage_complete` requires a
nonempty reviewed population, no unknown selected fees, no unresolved duplicate
rows, and reviewed gross equal to the economic source gross after aliases are
excluded. A false flag does not erase known reviewed subtotals.

`verified_target_fee_amount_minor` and `verified_target_net_amount_minor` count
only collections in exact-matching same-run Billing graphs. Missing or
conflicting graphs contribute neither gross, fee nor net to verified totals.
`target_fee_coverage_valid` requires exact gross coverage, known fees for every
proposed collection and equality of both proposed and verified fee/net totals.
It covers the proposed subset only; held reviewed payments remain outside the
import and are reported separately. It may be true while source fee coverage
is incomplete or the Academy graph has drifted, just as the existing Billing
gross-amount flag can be true independently of Academy state.

Net here means payment gross minus the reviewed transaction fee. It does not
prove provider settlement, bank payout, tax treatment, refunds or chargebacks.
No provider API is called and no fee/evidence is invented. Existing signed
review, source snapshot, journal/mapping, current authority, expiry and no-write
controls remain in force. These new controls do not set `financially_reconciled`
or `full_migration_complete`.

## Other source populations

The report also accounts for every `student_billing` row's reviewed historical
`total_due` using the signed tuition and student-write dispositions. It reports
the source obligation total and the tuition-held, write-held, and proposed
obligation amounts. Proposed obligations must equal the sum of the `amount_due`
values in exact-matching same-run V2 Billing graphs. The source obligation
coverage flag requires every billing row to have one tuition decision and the
amounts to partition exactly. This obligation check does not compare target
application mappings or independently authenticate evidence supporting
historical prices.

For V1 application and waitlist records, the report includes aggregate source
counts and validates their financial state: paid versus pending application
status and payment-reference/payer linkage; waitlist totals, deposit flags, and
the corresponding waitlist payment-ledger count. These are source-side checks
only. Target application/profile mappings are created by a separate signed
pending-application run and are not compared by this command. Use that run's
own journal and mapping provenance before claiming target application coverage.

To audit target applications from that separately signed run, use:

```sh
go run ./cmd/import-v1 reconcile-pending-applications REVIEW.json SIGNATURE.base64
```

This read-only command requires the pinned V1 snapshot, a complete matching
`academy_pending_applications` journal, and the migration reviewer permission.
It verifies every signed imported decision's application and profile mapping,
checks that the run has no extra application/profile mappings, and compares the
complete stored application/profile graph with the reviewed source projection.
Held decisions are counted but are not expected to have target graphs. It
reports aggregate counts separately for `cohort_applications` and `waitlist`,
partitioning each source population into imported and held decisions. The
per-table counts sum to the complete signed source decision set; this makes it
possible to compare the pending-application and financial reports' populations
without conflating application rows with waitlist rows. It fails closed on
missing, additional, or conflicting target data. It does not modify the source,
target, or journal.
This is target application coverage for that signed run, not full migration
reconciliation; `financially_reconciled`, `target_written`, and
`full_migration_complete` remain false.

Pending-application reconciliation rechecks review expiry and context after
inspection, before publishing `target_compared` or `status: reconciled`. A
review expiring during a target lock wait yields a nonzero exit,
`status: blocked` and `target_compared: false`, even when the completed journal,
mappings and both application/profile graphs match. Observed match counts can
remain for diagnosis, but are not a successful review result. The command does
not repair data or refresh the approval. Re-sign through the normal migration
review process. This operator review lifetime is unrelated to student admission
approval, draft retention or a live checkout/payment window.

`target_compared` means all proposed financial graphs and their linked Academy
graphs in this signed run match their V2 target state. Held decisions remain visible in `held_students`; they do
not invalidate comparison of the proposed subset. `rows_not_compared_with_target`
is expected to include every held or excluded source payment row. Other source
target mappings for application/waitlist records and external provider
authenticity are not certified. `financially_reconciled`,
`target_written` and `full_migration_complete` remain false: this is not an
independent provider-authenticity check, a comparison of every V1 financial row,
or a completion/cutover authorization. An incomplete/mismatched import journal,
changed source, missing mapping, revoked authority or expired review fails
closed with a nonzero exit.

The complete signed approval chain is validated both before work starts and
again after target inspection, before final target comparison/coverage flags
are published. If any approval expires during a lock wait or a long inspection,
the command returns a nonzero exit and `status: blocked`, with final
`target_compared`, `academy_target_compared`, `target_amount_coverage_valid`,
`target_fee_coverage_valid` and `target_obligation_coverage_valid` false even if
all inspected graphs matched. Completed observation counts may remain in that
blocked report for diagnosis; they are not a successful authorization result.
Cancellation/deadline at the publication boundary also fails closed. Renew and
re-sign approvals through the normal review process rather than modifying
signed bytes or treating a prior report as durable approval. No timeout or
expired review repairs, retries or rewrites the imported data.

No database migration or HTTP/OpenAPI change is needed. The existing Billing
adapter owns exact graph comparison; migration orchestration owns source and
signature binding, journal/mapping provenance, privacy-bounded reporting and
read-only execution.

The additive `reconciliation_blockers` field makes the remaining completion
limits explicit. Its fixed category/code pairs distinguish scope limitations
from held decisions and source/target discrepancies. Failed or expired reports
contain only `report_not_completed`; their partial counts do not constitute a
finished assessment. See the [blocker and operator action contract](financial-reconciliation-blockers.md).
