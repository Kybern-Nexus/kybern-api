# Legacy-ID mapping storage

MIG-002 provides the durable identifier registry consumed by the V1 import.
It does not expose an HTTP API and it does not copy data from V1. The registry
exists so MIG-003 and every rehearsal can resolve a source record to the same
V2 UUID without relying on a V1 UUID or creating a duplicate V2 record.

## Ownership and key model

The platform migration package owns `shared.legacy_id_mappings`. The table is
shared infrastructure because mappings may point to records owned by Identity,
Academy, Billing, Content, Consulting, or Workforce. It has no foreign keys to
those modules: `target_entity_type` and `target_id` form a polymorphic reference
whose existence is checked by the ETL stage that owns the target transaction.
This preserves module boundaries and keeps later service extraction possible.

A mapping key is:

1. source system, such as `kybern_v1`;
2. source entity type, which is the V1 table name;
3. opaque source ID; and
4. schema-qualified V2 target entity type.

Including the target entity type is deliberate. One V1 row may contribute to
different V2 entity types, but it may never resolve to two IDs of the same V2
entity type. Several V1 rows may resolve to one target after reviewed
de-duplication.

## Replay and conflict behavior

`LegacyIDRepository.Resolve` uses insert-on-conflict semantics followed by a
fresh lookup. This remains safe when concurrent workers try to register the
same key:

- one writer creates the immutable row;
- an exact replay returns the stored mapping and reports `Replayed=true`;
- a different target ID or mapping method returns the typed
  `ErrLegacyIDMappingConflict`; and
- the original run ID and creation timestamp remain unchanged.

The `generated`, `alias`, and `synthetic` methods make provenance explicit. A
`preserved` method does not exist because V1 UUIDs are never silently reused.
The reverse target index supports bounded alias and reconciliation lookups.

Rows are protected by a database trigger from update and delete. If a mapping
is wrong, the rehearsal must stop and the reviewed migration environment must
be rebuilt or a separately approved correction process introduced. Mutating a
mapping in place would make replay unsafe.

## Privacy and operations

Only opaque identifiers and a migration run UUID are stored. Source IDs accept
the characters used by numeric, UUID, and bounded opaque application keys;
whitespace and `@` are rejected so emails and other obvious personal lookup
values cannot be used as mapping keys. Names, phone numbers, message bodies,
credentials, tokens, payment evidence, and archived payloads never belong in
this table.

MIG-003 telemetry should count `created`, `replayed`, `alias`, `conflict`,
`not_found`, and `unavailable` outcomes by bounded source and target entity
type. Logs may contain run ID, source system, entity type, outcome, and bounded
reason code. They must not contain raw source IDs, target IDs, or database error
details. The repository returns typed, sanitized failures so callers can apply
that policy consistently.

## Verification

Migration tests verify complete up/down/reapply behavior, constraints, indexes,
and immutability against PostgreSQL. The repository integration test verifies
create, lookup, exact replay across runs, approved aliases, conflicting targets,
missing mappings, and concurrent writers against an isolated real database.

Run the focused test with:

```sh
make test-legacy-id
```
