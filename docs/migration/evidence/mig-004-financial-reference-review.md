# MIG-004 increment evidence: signed financial duplicate-reference review

Verification date: 2026-10-11

## Delivered increment

Added `import-v1 validate-financial-reference-review`, a read-only preflight for
repeated references across V1 student and waitlist payment ledgers. Signed
decisions are bound to the exact financial snapshot, database, row count,
cutover, actor and expiry. The command compares each decided group and its
complete member set with that snapshot. Undecided groups remain held.

The signed dispositions are `same_payment` (exactly one canonical source row;
all siblings remain evidence and are held/excluded) or `distinct_payments` (all
source rows remain selected, each with a distinct evidence reference for later
independent evidence validation). A same-payment decision additionally requires
matching amount, normalized payer and gateway. No source or target row is
changed and no row is deleted. Reports contain only aggregate counts and the
source/review SHA-256 values.

## Verification

- `make check` passed: formatting, vet, OpenAPI validation, `go test ./...`, and
  command builds.
- Full race-enabled `make test-integration` passed against local PostgreSQL
  `localhost:5435` and Redis `localhost:6380`.
- The compiled CLI integration test verified default-held groups, a signed
  canonical decision, source-snapshot drift rejection, output privacy, and
  unchanged source fingerprints and target import-run count.
- `git diff --check` passed.

## Boundaries

This is not proof that the referenced external evidence is authentic, nor does
it compose duplicate decisions into payment evidence, allocation, installment,
receipt or Billing materialization yet. Those existing validators continue to
block duplicate-source financial imports. `payment_evidence_validated`,
`external_authenticity_verified`, `target_compared`, `financially_reconciled`,
`target_written` and `full_migration_complete` remain false. There is no schema
or HTTP/OpenAPI change; MIG-004 remains in progress.
