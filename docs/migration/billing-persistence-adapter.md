# Billing persistence building block

This MIG-003 increment adds **domain-owned persistence**, not a migration operator
apply command. Signed financial-plan versions 1..3 remain read-only. No public
HTTP/CLI path invokes this writer; do not treat a prior preflight report as write
authority. MIG-003 and MIG-004 remain In Progress.

## Domain contract

`billing.LegacyPaymentGraph` contains a fully materialized `Payment` and up to
20,000 collections, each with a successful `Transaction`, whole `Allocation` and
`Receipt`. IDs, payer, Academy application subject, historical amounts/timestamps,
provider identity/reference, fee, receipt number and issuance policy are explicit
caller decisions. The adapter does not generate IDs, infer zero fees or channels,
approve signatures, map students/courses, backdate reissues, activate accounts or
grant roles. Collections must use the explicit `legacy_import` channel; source
evidence/review of all these values belongs to the later orchestrator.

Validation requires native model validity, matching obligation/transaction links,
one whole allocation and same-amount receipt per transaction, unique collection
IDs/numbers/provider identities/references, compatible creation/settlement/allocation/
receipt dates, and PostgreSQL microsecond-representable timestamps. It rejects
precision loss rather than silently rounding historical dates.

The final payment snapshot is reconstructed from a fresh pending obligation and
chronologically ordered allocations. Its amounts, status, status-change/paid dates
and update time must equal the supplied snapshot exactly. Pending, partial and
paid obligations are supported; cancelled, failed/unsettled attempts, partial
transaction splits and omitted receipts are not. Equal allocation times use a
stable transaction-ID order; source ordering is not assumed. Integer minor-unit
comparison remains exact above 2^53 and through native money bounds—no floats.

## Transaction ownership and quiet import

The intended later orchestration sequence is:

1. Verify fresh signed write intent, original evidence, bounded source snapshots,
   current authority and isolated target policy.
2. Resolve/validate Academy application and Identity destinations. An opaque
   Billing `SubjectID` is not proof that an application exists or is correct.
3. Begin one bounded cross-domain target transaction with consistent lock order.
   `LockLegacyPayments` obtains SHARE ROW EXCLUSIVE locks on the four Billing
   tables, with a five-second lock timeout, coordinating inspection/inserts with
   live collections. Use a supervised migration window; these locks block writers.
4. Check existing immutable import provenance before any replay comparison.
5. Call `ImportLegacyPayment`, then remaining Academy/installment/lock adapters,
   stable-ID mapping and immutable migration-journal persistence in the SAME
   transaction. Commit only after every stage succeeds.

The writer accepts only `database.Transaction`, never a pool, and does not commit
itself. It inserts a pending obligation, each successful transaction/allocation/
receipt, and advances the payment snapshot through existing domain transitions.
Any late uniqueness error or downstream caller failure rolls everything back
when returned from `WithinTransaction`; the caller must not swallow errors.

Insertion is deliberately INSERT-only: existing payment IDs, purpose/subject,
provider references/IDs and receipt numbers cannot be silently adopted or
overwritten. Database constraints and immutable collection triggers remain active.
There are no checkout sessions, webhook receipts, fabricated manual-payment audit
records, live payment-received events, notifications or receipt emails. Migration
manual evidence/provenance belongs to the later caller-owned journal, not invented
cash/bank-transfer details. No schema change is needed for this building block.

## Exact target inspection is not replay approval

`InspectLegacyPaymentGraph` compares every native field of the obligation and its
transactions, allocations and receipts, including fees, provider identities,
dates and currency. It reports `present` and `matches`; extra target collections,
different payer/content, missing links or evolved live state fail comparison.
Time-zone offsets representing the same instant compare equally; provider text
and all integer money fields remain exact.

These booleans cannot authorize adopting arbitrary matching live data. The later
orchestrator must first prove its own stable mappings and immutable signed-review/
source-digest import receipt. This adapter does not implement that provenance
journal or independently authenticate any evidence. A matching graph still fails
if inserted again—only the owning orchestrator may skip a proven replay.

Graph formatting is redacted and store failures use fixed, machine-checkable
conflict/unavailable errors rather than exposing PostgreSQL details containing
payer IDs or receipt references. Context cancellation is preserved. The adapter
logs nothing itself; the caller must emit aggregate-only audit/progress reports.

## Verification and remaining work

Real PostgreSQL integration verifies pending/partial/paid writes and exact reads,
no adoption, late receipt-collision rollback, downstream caller rollback, four
racing insertion attempts with one winner, immutable receipts/allocations,
additional-target-row rejection and zero live events. Unit tests cover graph/link/
amount/timeline/precision failures and redaction/exact comparisons.

The [historical enrollment building block](academy-enrollment-persistence.md)
now composes full-paid Billing and native Academy graphs with immutable historical
settlement provenance. It is still internal and does not enable operator apply.

Remaining: signed operator write scope, source-to-native Academy transformation,
original fee/evidence handling, installment/lock persistence, stable mappings,
immutable provenance/replay orchestration, actual reissue timing and delivery policy,
and source-to-target financial reconciliation. Do not run a real V1 financial
import using this building block alone. V1 and the main local database are untouched.
