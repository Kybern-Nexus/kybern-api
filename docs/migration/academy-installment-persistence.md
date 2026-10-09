# Historical Academy installment enrollment persistence

Internal MIG-003 building block following merged #200. This is not a signed
operator apply or source transformation. MIG-003/MIG-004 remain In Progress.

Migration 43 adds immutable Academy-owned installment enrollment receipts,
binding application/enrollment/payer, Billing payment/plan assertions, historical
initial activation, snapshot cutoff, initial current-lock identity/row/time and
canonical two-domain digest. No Billing SQL or cross-schema FK enters Academy.
Applied migrations 22/41/42 remain unchanged. A confirmed application needs a
live confirmed reservation OR bound historical full-payment/installment proof;
the new proof requires installment plan selection and forbids fabricated checkout
reservations or mixing full-payment provenance.

`legacyenrollment.InsertInstallmentEnrollment` validates both native graphs and
the previously reviewed relationship boundary. It requires matching imported
Identity provenance, locks Identity then Billing then Academy with five-second
lock waits, and inserts Billing financial/schedule/proof plus Academy application,
profile/enrollment/current lock/proof in one caller-owned transaction. Current
cohort capacity includes non-cancelled enrollments and unexpired held seats; it is
not backdated to historical enrollment. Missing targets or any downstream failure
must abort the entire transaction. Existing rows cannot be adopted or upserted.

Initial Academy/Billing provenance is SHA-256 canonical content binding, not
signature verification, source authenticity, operator authority or replay
approval. Equivalent UTC instants retain the digest without mutating candidates.
Exact inspectors compare original native rows and proof; later collections,
profile/lifecycle changes or lock releases fail original-content matching and
are never reset or repaired. Mappings/journal must govern any later replay.

Original current-lock owner/installment/time stay bound after import, while
genuine later live payments may release the lock normally. Initial provenance is
never rewritten to pretend it was imported in good standing. Manual suspension
remains independent. No synthetic payment/overdue/activation/release events,
student roles or onboarding emails are emitted during import. The unchanged live
handler processes actual new ledger/outbox events; this does not by itself grant
Identity permissions to an imported user.

Only confirmed installment enrollments are supported here. Pending/sub-initial
applications need their own separate persistence contract. Released historical
lock history is not inferred or reconstructed from the current-lock candidate.
Signed source lock evidence/financial reviews must still bind the eventual
operator's materialized candidate, in the same reviewed write scope.

Empty down/up is reversible; a populated downgrade exclusively locks receipts
and refuses proof destruction. Restore the reviewed pre-import snapshot; never
force migration versions or erase historical proof. Rehearsal commands require
clean version 43 exactly and reject 42/44/dirty 43. Historical evidence documents
retain their originally observed versions.

Remaining: signed write authority/source authenticity and transformation, stable
mappings/journal/replay composition, reviewed student role policy, pending
application import and full source-to-target financial reconciliation.
