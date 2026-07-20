# ADR-0002: Use Separate Frontend Repositories

Status: Accepted

## Context

Kybern products have different users, workflows, and release cadences.

## Decision

Use separate repositories for:

- Main website
- Academy web application
- Admin web application
- Shared UI package

The Go backend remains in `kybern-api`.

No Nexus enterprise frontend is created until an authenticated enterprise
product is defined.

## Consequences

- Frontends deploy and release independently.
- Shared UI and API packages require semantic versioning.
- OpenAPI compatibility checks are required for cross-repository coordination.
