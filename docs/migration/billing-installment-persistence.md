# Historical Billing installment persistence

Internal MIG-003 building block only. No new operator apply or HTTP API exists;
all existing financial/enrollment preflights remain read-only. Do not call the
writer as a standalone importer. MIG-003/MIG-004 remain In Progress.

`LegacyInstallmentGraph` contains the validated native historical payment graph,
one explicit plan, ordered installment rows and reviewed snapshot time. Pending,
sub-initial partial, activated partial and fully paid schedules are supported.
Amounts are exact NGN integers with overflow-safe schedule totals; 2–12 consecutive
rows sum to the obligation and begin with its explicit initial amount. Uneven
historical installments are preserved instead of reconstructed by equal splitting.

Activation, completion and installment paid times match cumulative whole-transaction
crossings; allocations must occur at their settlement instants. Due dates use the
existing UTC calendar-day interval policy anchored at the later of historical cohort
start/activation. Overdue evidence must be strictly after due+grace, no later than
the snapshot/row update and (if paid) settlement. Unpaid past-grace rows must retain
overdue evidence. Future due dates are permitted; future lifecycle relative to the
snapshot, lossy timestamp precision, duplicate IDs, wrong links/currencies, missing
rows, fabricated activation events and incompatible schedules fail closed.

Migration 42 replaces only the old live-only immediate event requirement with a
deferred exact live-event OR historical-receipt requirement. It preserves timeline
checks, FK/uniqueness and live initialization semantics. Immutable Billing receipts
bind plan/payment, original activation (or pending state), snapshot and versioned
SHA-256 original graph digest. The digest covers payment/collections and every
schedule field, with canonical UTC dates and stable collection ordering; it is not
trusted signature verification, authenticity proof or replay approval.

Pending imports can later activate with a genuine live event and retain initial
pending provenance. Historical activation keeps its original instant and no event
ID; later collection/completion is allowed without rewriting original proof.

The caller holds a bounded transaction and calls `LockLegacyInstallments`: Billing
payments/collections first, then plans/rows/receipts, with five-second lock waits.
`ImportLegacyInstallments` inserts the entire payment graph, plan, schedule and
receipt, then returns without COMMIT. All failures must propagate so late proof,
downstream Academy/mapping/journal failures roll back everything. Insertion never
adopts existing live rows. Inspection compares full native content and immutable
receipt; later edits/collections fail exact matching and are never reset.

No activation/overdue events, roles, emails, checkout/webhook state or fabricated
manual-payment audit records are emitted. Any unpaid overdue schedule requires the
atomic [Academy installment composer](academy-installment-persistence.md) to bind
explicitly reviewed Academy lock provenance in the SAME transaction; this
Billing-only adapter does not implement or waive that requirement.
Until signed write authority, source authenticity/transformation, mappings,
journal/replay and reconciliation are integrated, no public import is enabled.

Empty migration down/up is reversible. Populated down takes an exclusive receipt
lock and refuses proof destruction; restore the reviewed pre-import snapshot. Never
force versions or erase immutable receipts to downgrade. The shared rehearsal target
requires clean version 43 exactly; 42/44/dirty 43 remain blocked. Historical evidence
documents retain their originally observed versions.
