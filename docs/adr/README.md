# Architecture Decision Records

| ADR | Decision | Status |
|---|---|---|
| [0001](0001-modular-monolith.md) | Go modular monolith | Accepted |
| [0002](0002-repository-boundaries.md) | Separate frontend repositories | Accepted |
| [0003](0003-domain-schema-isolation.md) | PostgreSQL schemas isolate domains | Accepted |
| [0004](0004-transactional-outbox.md) | Transactional outbox with database polling | Accepted |
| [0005](0005-independent-products.md) | CMP and Guardrail remain independent | Accepted |
| [0006](0006-api-gateway.md) | All public backend traffic enters through an API Gateway | Accepted |
| [0007](0007-authentication-and-sessions.md) | Identity-owned password authentication and opaque sessions | Accepted |
| [0008](0008-workforce-and-independent-product-access.md) | Separate workforce relationships and independent-product access | Accepted |

ADRs are immutable after acceptance. A superseding decision receives a new ADR
and links to the decision it replaces.
