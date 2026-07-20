# ADR-0001: Adopt a Go Modular Monolith

Status: Accepted

## Context

Kybern requires strong business boundaries without the operational cost of
premature microservices.

## Decision

The V2 backend is one Go modular monolith with isolated Identity, Academy,
Billing, Consulting, Content, and Admin modules.

It produces API, worker, and migration processes from one repository. These are
runtime roles, not separate business services.

## Consequences

- Local development and deployment remain simple.
- Cross-module boundaries require automated enforcement.
- A module can be extracted when scaling, security, deployment, or ownership
  provides a demonstrated reason.
- The application remains one coordinated release until extraction occurs.
