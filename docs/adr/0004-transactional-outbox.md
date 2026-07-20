# ADR-0004: Use a PostgreSQL Transactional Outbox

Status: Accepted

## Context

Kybern needs reliable internal events and external side effects without adding
a message broker during the initial platform phase.

## Decision

Persist business changes and outbox events atomically in PostgreSQL.

A separate worker process polls and claims pending events with database row
locking. Redis may provide wake-up signalling but is not required for
correctness.

## Consequences

- Event production is atomic with business state.
- Consumers must be idempotent.
- Delivery is at least once.
- Retry, failure, replay, retention, and observability must be implemented.
- The design can later publish to SQS, SNS, or another broker without changing
  domain rules.
