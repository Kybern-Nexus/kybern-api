# ADR-0003: Use PostgreSQL Schemas for Domain Isolation

Status: Accepted

## Context

Backend modules require enforceable data ownership while retaining one
transactional PostgreSQL platform.

## Decision

Use schemas:

- `auth`
- `academy`
- `billing`
- `consulting`
- `content`
- `admin`
- `shared`

Schemas isolate business domains. They do not represent customer tenants.
Customer tenancy is modelled explicitly with organization identifiers when a
capability requires it.

## Consequences

- Modules can own migrations and database permissions.
- Cross-domain transactions remain possible through application orchestration.
- SQL and CI checks must prevent accidental cross-schema access.
- Future domain extraction has a defined data boundary.
