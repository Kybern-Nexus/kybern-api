# Kybern API V2

Kybern API V2 is the backend platform for Kybern Nexus and Kybern Academy.

The application is implemented as a Go modular monolith with strict domain
boundaries and independently runnable API, worker, and migration processes.

## Status

Architecture baseline and implementation planning.

## Repository Processes

The repository is designed to produce three executables:

- `cmd/api-gateway`: the only HTTP ingress used by frontend applications
- `cmd/worker`: outbox consumers and scheduled background work
- `cmd/migrate`: controlled database migration runner

The API and worker foundations are runnable. The migration executable will be
introduced with the PostgreSQL adapter.

## API Gateway

Frontend applications communicate only with the API Gateway. The gateway owns:

- HTTP routing and API versioning
- Request IDs, logging, recovery, and response policy
- CORS and trusted-proxy policy
- Distributed rate limiting
- Session-cookie extraction and session enforcement
- Authentication context propagation

Identity remains the source of truth for users and sessions. The gateway
validates sessions through an Identity port; it does not own credentials or
session records. Business modules remain responsible for domain authorization.

The API is a modular monolith. A module owns its domain model, use cases,
database schema, API surface, and events. Modules must not query another
module's tables or import another module's internal implementation.

## Product Scope

Included:

- Shared identity and access management
- Kybern Academy
- Academy billing
- Consulting leads and engagement workflows
- Public content management
- Platform administration
- Notifications, media, audit, events, and observability

Excluded:

- Kybern CMP
- Guardrail CLI

CMP and Guardrail are independent products and integrate with this platform
only through explicitly versioned contracts if required in the future.

## Architecture Documentation

- [Platform overview](docs/architecture/overview.md)
- [Domain boundaries](docs/architecture/domain-boundaries.md)
- [Repository strategy](docs/architecture/repository-strategy.md)
- [V1 migration baseline](docs/migration/v1-capability-matrix.md)
- [Initial event catalogue](docs/architecture/event-catalogue.md)
- [Architecture decisions](docs/adr/README.md)
- [Implementation plan and progress](docs/implementation/plan.md)
