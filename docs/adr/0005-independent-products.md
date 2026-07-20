# ADR-0005: Keep CMP and Guardrail Independent

Status: Accepted

## Context

CMP and Guardrail are existing projects with product purposes, security
profiles, deployment models, and release cycles distinct from the current
Kybern website and Academy platform.

## Decision

CMP and Guardrail are not implemented or migrated as part of Kybern Platform
V2.

The V2 platform may reference their public product information. Future
integration requires a versioned contract and a new architecture decision.

## Consequences

- V2 scope remains focused on migrating existing website and Academy behaviour.
- The Consulting module does not own CMP telemetry or Guardrail API keys.
- Future shared identity or entitlement integration is designed deliberately.
