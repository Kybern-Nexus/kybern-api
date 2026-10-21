# Financial reconciliation blockers

`reconcile-financial-target` now includes `reconciliation_blockers`, an additive
array of fixed `{ "category": "...", "code": "..." }` objects. It does not add
a command, a write path, a new authorization, or a new readiness/completion flag.

The list answers why this report cannot establish **full** reconciliation.
`target_compared: true` still means the signed imported Academy/Billing subset
matches. It does not mean the list is empty. In particular, scope limitations
remain even when every implemented source and target control passes.

## Categories and actions

| Category | Code | Required action or interpretation |
|---|---|---|
| `report` | `report_not_completed` | The command failed or its review expired. Inspect the fixed stderr error; no complete blocker assessment was produced. Partial matching counts are diagnostic only. |
| `scope` | `external_authenticity_not_established_by_report` | Authorized finance review must independently establish provider/manual evidence origin and record meaning. A matching hash or signature is not that proof. |
| `scope` | `artifact_integrity_not_checked_by_target_report` | Use the separate original-artifact verifier with the exact signed payment evidence and private original bundle. This target command does not consume that bundle or authenticate another report's output. |
| `scope` | `original_application_target_coverage_outside_financial_run` | Original V1 application/waitlist rows exist. This financial run compares student-derived paid graphs, not every original form's target linkage. Separately signed pending-run reports cover only their own imported/held decisions; do not assume that alone proves all paid-form or cross-run coverage. |
| `held` | `tuition_rows_held` | Resolve held historical obligations using reviewed historical tuition evidence, not today's course price. |
| `held` | `duplicate_payment_rows_held` | Finance must sign a source-bound duplicate disposition. Never silently delete, merge or import both copies. Reviewed same-payment aliases are not classified as unresolved holds. |
| `held` | `payment_allocation_rows_held` | Resolve the signed plan's held allocations, including unlinked deposits, without guessing a student/course. |
| `held` | `student_financial_write_rows_held` | Payment or obligation rows remain outside the signed write scope. Resolve that financial scope explicitly; a held student without financial rows does not trigger this code. |
| `source` | `payment_source_coverage_incomplete` | Payment row or integer-amount partitions do not establish complete source accounting. Inspect source counts/amount flags. |
| `source` | `obligation_source_coverage_incomplete` | Reviewed tuition/write decisions do not establish complete obligation accounting. |
| `source` | `application_financial_source_discrepancies` | Original application status/reference/payer checks did not pass. |
| `source` | `waitlist_financial_source_discrepancies` | Waitlist totals, deposits or ledger checks did not pass. |
| `source` | `source_fee_coverage_incomplete` | Fees are not fully reviewed across the economic source population. Unknown fees are not zero; unresolved duplicate rows cannot be silently included. |
| `target` | `target_graphs_do_not_match` | At least one proposed Academy/Billing graph did not establish an exact match. Inspect graph counters; do not repair live data during reporting. |
| `target` | `target_payment_amount_coverage_incomplete` | Proposed gross collections are not fully covered by exact-matching target graphs. |
| `target` | `target_fee_net_coverage_incomplete` | Proposed reviewed fee/net amounts are not fully covered by exact-matching target graphs. |
| `target` | `target_obligation_amount_coverage_incomplete` | Proposed obligations are not fully covered by exact-matching target graphs. |

The `scope` entries describe what **this command does not establish**. They do
not assert that finance evidence or a successful companion verification is
missing or invalid elsewhere. Separate proofs must retain their signed source,
target, actor, run and evidence bindings; do not clear blockers by editing JSON,
combining unrelated report counts or treating a past report as durable approval.
The two authenticity/artifact scope entries are always present in a completed
target report. Original-form target scope appears only when original application
or waitlist rows exist.

## Output and safety contract

- Categories/codes are fixed strings in deterministic order, at most 16 entries
  for a completed assessment. No source ID, reference, email, path, evidence
  content or dynamically constructed error appears in the list.
- Any report emitted by a failed invocation contains only the
  `report/report_not_completed` marker, including when an approval expires after
  graph inspection. CLI failures before a verified approval is loaded may emit
  no JSON report at all. This does not mean
  that expiry/provenance/configuration is the only underlying blocker; the
  assessment did not finish. Existing status, error and exit semantics remain.
- A completed discrepancy report still exits according to the existing CLI
  contract. Inspect status, final flags and categories, not exit zero alone.
  Academy-only drift produces a graph blocker without inventing Billing amount
  discrepancies; missing/conflicting Billing graphs also withhold their amount
  coverage.
- Every cause is reported once. Both held payment and obligation rows share the
  student-financial-write code. Resolved same-payment aliases are not unresolved
  duplicate holds, and unrelated nonfinancial student holds are not financial
  write holds.
- Consumers must treat unknown future codes/categories conservatively, not
  discard them to produce a green result. Never use list length as migration
  completion or import/cutover authority.

`financially_reconciled`, `target_written` and `full_migration_complete` remain
false. Existing signature, expiry, permission, snapshot, journal/mapping,
read-only and privacy controls are unchanged. No provider API or email is called,
no hold is resolved, and no source/target record is changed. MIG-004 stays In
Progress until the outstanding evidence and full coverage are actually proven.
