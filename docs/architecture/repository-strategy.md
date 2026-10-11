# Repository Strategy

## Backend

Repository: `kybern-api`

This repository contains the Go modular monolith, workers, database migrations,
API contracts, application container definitions, and backend operational documentation.

It produces independently runnable processes without turning business modules
into distributed services:

```text
cmd/api-gateway
cmd/worker
cmd/migrate
```

`cmd/api-gateway` is the only public backend ingress. While modules are
in-process, the Gateway dispatches to their HTTP transports directly. If a
module is extracted later, its Gateway adapter can route to the service without
changing frontend contracts.

## Frontends

Each frontend application has its own repository:

- `kybern-web`
- `kybern-academy-web`
- `kybern-admin-web`

There is no `kybern-nexus-web` in the initial V2 scope. Consulting remains part
of the main public website until an authenticated enterprise product is
defined.

Shared frontend components live in:

- `kybern-ui`

## Contracts

The backend OpenAPI document is authoritative for HTTP contracts.

Contract workflow:

1. Change the OpenAPI specification.
2. Run schema and backward-compatibility validation.
3. Implement the backend change.
4. Publish a versioned TypeScript client when required.
5. Upgrade consuming frontend applications intentionally.

## Extraction Readiness

A backend module may be considered for service extraction only when at least
one of these is demonstrated:

- Independent scaling profile
- Independent deployment cadence
- Dedicated team ownership
- Security or failure-isolation requirement
- Technology requirement incompatible with the monolith

Before extraction, a module must already have:

- Exclusive data ownership
- Stable ports and contracts
- No cross-module database access
- Explicit events
- Independent tests
- Module-level telemetry

Extraction replaces an in-process adapter with a network or messaging adapter;
it should not require rewriting core domain rules.

## Cloud infrastructure — 2026-10-11

`kybern-infra` owns V2 AWS resources through Terraform modules and environment
roots/tfvars. Application repositories own Dockerfiles and app deployment workflows.
The existing shared EC2/V1 resources are referenced, not adopted automatically.
No Terragrunt layer is required for the initial staging environment.
