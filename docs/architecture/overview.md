# Kybern Platform V2 — Architecture Overview

## Status

Accepted implementation baseline.

## Objective

Kybern Platform V2 replaces the existing portfolio and Academy backend with a
maintainable platform while preserving current user-facing behaviour and
creating safe boundaries for future growth.

V2 is a greenfield implementation. The V1 repository remains unchanged and is
the behavioural and migration source.

## Products in Scope

- Kybern public website and consulting lead generation
- Kybern Academy
- Kybern administration
- Kybern workforce lifecycle and internal-product access foundation

## Products Out of Scope

- Kybern Cloud Management Platform (CMP)
- Guardrail CLI

CMP and Guardrail remain independent products with their own repositories,
release cycles, data, and security boundaries.

## Runtime Shape

```text
Independent Next.js applications
        |
        v
Kybern API Gateway
        |
        v
Go modular monolith modules
        |
        +-- Identity
        +-- Academy
        +-- Billing
        +-- Consulting
        +-- Content
        +-- Workforce
        +-- Admin
        |
        +-- Application orchestration (module ports only)
        |
        v
PostgreSQL domain schemas
```

The backend repository also produces:

- An API Gateway process as the only public backend ingress
- A worker process for events, notifications, and schedules
- A migration process for controlled database changes

Cross-module business journeys live in a thin application-orchestration layer.
That layer may compose public module use cases and versioned event contracts;
it does not query module tables, own domain state, or move business rules out
of the owning modules.

Outbound notification providers sit behind the generic Platform notification
port. Orchestration selects a namespaced template and supplies bounded public
parameters plus an explicitly protected one-time action; Platform adapters own
provider formatting and transport. A raw action secret cannot be formatted or
JSON-serialized accidentally and never travels through the transactional
outbox.

## Platform Principles

1. Business capabilities define module boundaries.
2. PostgreSQL is the source of truth.
3. Redis is optional infrastructure for caching, rate limiting, and wake-up
   signalling.
4. Business changes and their outbox events commit atomically.
5. Every external operation is retryable and idempotent where possible.
6. Authorization is enforced by the API, never trusted to frontend code.
7. Admin is a control plane; it does not bypass module ownership.
8. Database schemas isolate domains, not customers.
9. Customer tenancy is modelled explicitly with organization identifiers where
   the business capability requires it.
10. Modules are designed for extraction, but remain in-process until scaling or
    ownership provides a concrete reason to separate them.
11. Frontend applications never address business modules or future extracted
    services directly; public traffic enters through the API Gateway.
12. A human Identity, a Workforce relationship, coarse product entry, and
    resource-specific authorization are distinct facts with separate owners.

## Independent product access

CMP and Guardrail remain outside this repository and deployment. Kybern staff
may eventually authenticate to those products through a versioned federation
contract backed by Kybern Identity and explicit namespaced permissions. The
independent product owns every client, project, environment, and
resource-specific authorization decision and never reads Kybern API tables or
reuses its opaque browser sessions.

External client access, organization membership, and client credentials are
owned by the independent product unless a later architecture decision broadens
the shared Identity boundary. See
[ADR-0008](../adr/0008-workforce-and-independent-product-access.md).
The required deployment and incident controls are recorded in the
[independent-product trust-boundary runbook](../operations/independent-product-trust-boundary.md).

## Observability Foundation

The shared platform telemetry package owns OpenTelemetry provider and exporter
lifecycle. The API Gateway depends on that capability through a narrow HTTP
instrumentation interface, keeping business modules independent of the ingress
transport and of any specific monitoring vendor.

Inbound HTTP requests continue W3C Trace Context and baggage, create server
spans, and attach trace and span identifiers to structured operational logs.
Prometheus-compatible process, Go runtime, and HTTP server metrics are available
through the operational `/metrics` route. Local development and CI use only the
in-process Prometheus exporter; the later operations milestone may attach OTLP
or CloudWatch export without changing module boundaries.

## Initial Deployment Direction

- AWS ECS Fargate
- Aurora PostgreSQL
- ElastiCache Redis
- S3
- SES
- ECR
- CloudFront, WAF, Route 53, and ACM
- CloudWatch logs, metrics, traces, dashboards, and alarms
- Terraform
- GitHub Actions

Cloud resources will be introduced incrementally. Local development and
automated tests must not require AWS.
