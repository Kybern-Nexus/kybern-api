# Historical enrollment persistence building block

This is internal domain persistence, not an operator apply command or production
migration. Existing enrollment/financial CLI preflights remain read-only. Neither
MIG-003 nor MIG-004 is complete. Do not invoke the adapters as a standalone importer.

## Historical causation versus live enrollment

Live seat confirmation still requires a confirmed checkout reservation with a
real Billing event reference. V1 history does not prove a V2 checkout window or
event ID. Migration 41 adds `academy.legacy_enrollment_receipts` as a separate,
immutable historical-causation record; it does not create fictitious reservations,
events, webhook receipts or checkout sessions. Applied migrations 7/22 are unchanged.

The receipt references the application/enrollment within Academy and records the
Billing payment ID, payer, full-settlement amount/currency/time and SHA-256 initial
graph digest. Academy owns the receipt and never reads Billing tables; cross-domain
references have no database foreign keys. The composition validates the native
Billing graph through its domain port, in the same target transaction.

Deferred database checks bind the receipt to the confirmed full-payment application,
learner, enrollment hierarchy and confirmation instant, reject payment locks and
any attached checkout reservation. Later ordinary enrollment suspension, completion,
cancellation or disqualification is allowed without rewriting historical causation.
UPDATE/DELETE of a receipt is forbidden. Exact matching content is not replay authority.

The digest format `academy-full-payment-v1` covers both materialized graphs, including
profile answers, receipt policy, exact integer amounts and historical dates. Time
zones normalize to UTC; collections sort by allocation instant then transaction ID.
The digest is not a signature, external evidence verification or permission grant.
Opaque Billing references and imported Identity receipts alone cannot establish
authentic enrollment eligibility. Trusted signed write intent must still be checked
by the later operator coordinator.

## Internal adapter contract

`academy.LegacyEnrollmentGraph` contains an explicit confirmed full-payment
application, profile and native enrollment. Missing profile answers remain missing;
no invented current laptop/experience responses are filled in. Native model validity,
hierarchy, lifecycle dates and PostgreSQL microsecond precision are mandatory.
Installments and payment locks deliberately fail validation for now.

`legacyenrollment.InsertFullPayment` verifies identical Academy/Billing learner and
application, a ledger-derived fully paid obligation and matching settlement time.
It requires exact imported Identity provenance, locks that subject, then locks
Billing before Academy with five-second lock bounds. The caller must hold one
bounded transaction and return every failure. Historical non-cancelled enrollment
must fit cohort capacity, accounting for existing non-cancelled enrollments and
currently unexpired held seats; imports do not backdate the capacity evaluation.

The composition inserts Billing first, then Academy application/profile/enrollment
and immutable receipt. Everything is INSERT-only. Conflicts, downstream mapping/
journal failures and deferred binding failures roll back both domains. Graph
inspection compares exact native content plus receipt fields/digest; missing proof,
extra reservations or later live edits fail comparison without repairing them.
No roles, onboarding messages, learning events or outbox events are emitted.

## Rollback and deployment

Empty-target migration 41 supports down/up and the full migration lifecycle.
Once historical receipts exist, down refuses to erase them. Restore the reviewed
pre-import target snapshot for migration rollback; never delete proof or fabricate
live reservations to force a downgrade. A failed down leaves migration-engine dirty
state for operator investigation; do not blindly force a version.

The shared rehearsal guard now requires clean version 41 exactly; 40, 42 and dirty
41 are rejected. Operator prerequisite docs are updated while historical evidence
retains the versions originally observed. No main local database migration or V1
write is required for the tests: they create and clean up isolated target databases.

## Remaining work

Before exposing apply, bind fresh trusted enrollment/financial write approval,
source authenticity, stable destination mappings, original evidence and immutable
journal receipts to these graphs in the SAME transaction. Implement safe replay
that preserves later restrictions, installments/locks, explicitly reviewed student
role eligibility, receipt reissue policy and complete source-to-target reconciliation.
No existing read-only signature may implicitly acquire write authority.
