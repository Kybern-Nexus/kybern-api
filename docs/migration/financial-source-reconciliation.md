# V1 financial source reconciliation

```text
import-v1 reconcile-financial-source CUTOVER_RFC3339
```

This first MIG-004 increment checks internal consistency of the reviewed V1
financial source. It compares immutable payment-history and waitlist-transaction
amounts to mutable stored totals, checks references and paid-application evidence,
and emits aggregate discrepancies. It does not write the source, connect to V2,
approve provider payments, grant access or import financial records.

## Operator workflow

1. Use a trusted V1 snapshot at the reviewed clean migration version 32. Later
   schema versions require separate mapping/review and are rejected.
2. Configure a least-privilege read-only `KYBERN_V1_DATABASE_URL`.
3. Choose a past cutover timestamp and run the command, retaining the JSON output
   in the restricted migration evidence store.
4. Resolve the reported discrepancies. Retain separate provider exports and
   explicit manual-payment evidence for the later signed financial review.

The source is pinned to commit `8bcdc5248d998eeca681d3adf424e8693ebc5c7b` and
migration tree `7963bd08d15a4603fd9a97c52ca65ae7fdfd3f30`. The command validates
the complete schema inventory before extraction and reads six explicit source
views: students, student billing, payment history, waitlist, waitlist transactions
and cohort applications. It never selects names, phones, goals, password hashes,
tokens or sessions. Emails are normalized through Identity only to check that
paid applications and referenced ledger payments concern the same address.

## Checks

| Evidence | Check |
|---|---|
| Student payment ledger | positive canonical integer amount, known gateway, valid source ID/owner/reference and timestamp no later than cutover |
| Student billing totals | stored total paid equals student ledger sum; no overpayment against V1 total due; billing status agrees with stored amounts |
| Waitlist ledger | positive canonical integer amount, valid source ID/owner/reference and timestamp |
| Waitlist totals | stored total paid equals waitlist ledger sum; deposit flag agrees with zero/positive stored total |
| All ledger references | uniqueness within and across the two ledgers |
| Paid applications | exact reference matches one valid, unambiguous ledger row with the same normalized email |
| Pending applications | flag an existing matching payment requiring review |
| Manual payments | require separate approved manual-payment evidence |
| Payment locks | require evidence linking the lock to a concrete overdue installment |

Only literal V1 `Paid`/`Pending` application statuses and
`good_standing`/`paid_in_full`/`payment_locked` billing statuses are recognized.
Unknown values are review blockers. Invalid/null IDs, emails, amounts, timestamps
and references are counted by fixed reason codes. The report never prints the
individual source row or reference.

V1 amounts are kobo under the reviewed NGN mapping contract. The engine uses
integer minor units and checks int64 overflow; it performs no multiplication,
division, rounding or float conversion. Invalid monetary input produces a
discrepancy, not a guessed value. `totals_complete` is false when a ledger amount
cannot be parsed or safely summed; then reported totals are partial observations
and cannot be used for financial decisions. Even complete numeric totals remain
unverified source evidence until the external reconciliation is performed.

Student and waitlist ledger totals are reported separately. There is deliberately
no combined gross total: a deposit can appear in both systems after transition,
so adding them risks counting the same charge twice. A shared reference is a
blocking discrepancy requiring explicit disposition, never an implicit merge,
alias, skipped payment or automatic amount deduction.

## Report semantics

- `source_checks_passed` means the implemented source consistency checks have
  no reason codes. An empty source can meet that condition; counts remain zero
  and it does not establish a completed migration.
- `status` is `source_discrepancies` or
  `source_checks_passed_pending_external_reconciliation`.
- `snapshot.source_rows` counts the two ledger tables' combined row count.
  The SHA-256 binds all six selected source views, including raw email spelling,
  stored totals, gateway, references, application status and ledger/application
  timestamps. It is deterministic for the same source snapshot and reflects
  drift in any inspected value. It is evidence of reviewed content, not proof
  of source authenticity.
- `currency: "NGN"` records the reviewed V1 kobo contract; V1 stores no per-row
  currency, so this is not provider currency verification.
- `provider_evidence_verified`, `reviewed_tuition_verified`, `target_compared`,
  `financially_reconciled`, `target_written`, and `full_migration_complete`
  remain false.

The process exits zero when it successfully produces a report, including a
report of financial discrepancies. Operators must inspect flags/reasons, not
treat exit zero as cutover readiness. Invalid configuration, schema, source
connection, bounds or query failure exits nonzero without a partial report.

## Bounds and privacy

Extraction uses one PostgreSQL repeatable-read, read-only transaction with UTC
timestamp serialization, a 30-second overall context, ten-second statement
timeouts, 10,000 rows per inspected table, 1 MiB per JSON row and 64 MiB across
the extracted views. The report contains only aggregate counts, monetary totals,
fixed reason codes and source snapshot metadata. Treat monetary aggregates,
snapshot hashes and restricted evidence files as migration-administrator data;
do not expose the command as a public API.

## Verification and remaining scope

The actual compiled CLI is tested with PostgreSQL-enforced read-only connections
and source fingerprints on every invocation. It runs with both the generic CI
fixture and real V1 SQL materialized from the pinned Git commit. Cases include
valid partial payments/deposits, stale mutable totals, overpayment, reference
duplication across ledgers, wrong application email, missing payment evidence,
manual-payment requirements, future timestamps, dirty source and row limits.
The generic fixture also permits malformed decimals and broken foreign keys
that real V1 types/constraints independently prevent. Domain tests cover int64
overflow and ambiguous/negative/zero payment amounts.

Before MIG-004 is complete, later increments must bind approved provider exports,
manual evidence, reviewed target course tuition and currency, financial
deduplication decisions, allocation/receipt/obligation/installment plans, and
source-to-V2 per-entity comparisons. This report cannot authorize historical
payment activation or satisfy the signed enrollment review's financial
prerequisite by itself. MIG-003 and MIG-004 remain In Progress.
