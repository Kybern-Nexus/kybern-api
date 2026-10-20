# MIG-004 — Final approval expiry gate

## Scope and reproduced failure

`reconcile-financial-target` previously validated its signed apply approval only
at entry. Its graph materializers rechecked underlying proposal reviews, but
did not recheck the separately signed, potentially shorter-lived apply approval
before publishing success.

The regression creates real isolated Identity/catalogue and financial imports,
signs an eight-second apply approval before the first committed import, and
records that exact approval digest in the immutable journal. It then starts the
compiled reconciliation CLI, blocks its target mapping inspection with a real
PostgreSQL table lock, observes the blocked query through `pg_stat_activity`,
and releases the lock 100ms after approval expiry. No clock injection, forged
verified struct, modified journal or disabled domain guard is used.

Against the previous implementation the command exited zero and published
`billing_target_graphs_match`, `target_compared: true` and coverage success
despite expiry. The new final gate revalidates the complete signed chain and
context before setting final success flags. The regression requires nonzero,
`status: blocked`, all final target coverage flags false, one matched Academy
and Billing graph (proving inspection finished), unchanged database fingerprints
and no private output. Previously observed counts are retained as diagnostics,
not as successful approval evidence.

## Verification

- Reproduce failure against the old production code with the new real CLI test.
- Repeat the fixed regression under the race detector.
- Run the expiry regression plus normal installment, full-payment and
  receipt-reissue compiled CLI journeys against the exact pinned V1 SQL tree.
- Run `make check` and full race-enabled PostgreSQL/Redis integration.
- Unit-check the exact approval expiry boundary and the independent embedded
  duplicate-reference review lifetime; an unexpired outer approval must not
  hide a missing or expired required reference review.

## Boundaries

This changes no HTTP contract, schema, payment data, mapping, journal, role or
event. Tests use isolated databases and pinned V1 SQL copied read-only from
commit `8bcdc5248d998eeca681d3adf424e8693ebc5c7b`, tree
`7963bd08d15a4603fd9a97c52ca65ae7fdfd3f30`. Main local is not migrated or
imported; external financial evidence and full reconciliation remain pending.
MIG-004 remains In Progress.

## Local results

- The new regression failed against the previous implementation in 17.957s,
  demonstrating a zero exit and success flags after approval expiry.
- The fixed race-enabled regression passed twice (42.336s combined).
- On the final production code, normal installment, full-payment,
  receipt-reissue and expiry CLI journeys passed against the exact pinned V1
  SQL in 51.487s combined.
- `make check` passed: formatting, vet, OpenAPI validation, unit tests and all
  command builds.
- The final full race-enabled PostgreSQL/Redis suite passed; V1-import package
  139.324s. Publication-expiry unit cases passed ten race-enabled repetitions.
- Main local remains clean schema 50; isolated targets use schema 55. Test
  databases cleaned up; the pre-existing unowned database was left intact.
