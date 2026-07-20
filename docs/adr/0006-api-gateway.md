# ADR-0006: Use an API Gateway as the Public Backend Ingress

Status: Accepted

## Context

Kybern has multiple frontend applications and multiple backend business
modules. Public clients need a stable boundary for authentication, traffic
policy, routing, and future module extraction.

## Decision

All frontend applications communicate with `cmd/api-gateway`.

The Gateway owns:

- Routing and API versioning
- Rate limiting
- Session extraction and enforcement
- Request identity and tracing
- CORS, request limits, timeouts, and recovery
- Public response and error policy

Identity owns users, credentials, and durable session state. The Gateway
validates sessions through an Identity application port.

Business modules own authorization decisions and business workflows.

Initially the Gateway and business modules run in the same Go modular monolith
process. The boundary is architectural rather than a network hop.

## Consequences

- Frontends receive one stable API surface.
- Edge policy is implemented consistently.
- The Gateway must remain free of product business rules.
- Gateway availability becomes platform-critical.
- Future extracted services remain behind the Gateway.
- Internal service credentials and routing will be required when a module is
  extracted.
