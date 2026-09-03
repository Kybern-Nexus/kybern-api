# ADR-0008: Separate Workforce Relationships and Independent Product Access

Status: Accepted

## Context

Kybern operates several business arms, initially Academy, Consulting,
Contracting, and Staffing. A single person may participate in more than one of
them: an Academy instructor may also deliver a consulting engagement, an
alumnus may later work as a contractor, and a platform administrator is not
necessarily permitted to operate client infrastructure.

The Cloud Management Platform (CMP) remains an independent product under
[ADR-0005](0005-independent-products.md). It has its own repository, runtime,
database, infrastructure, security boundary, and eventual product team. CMP is
an internal Kybern operations product at launch: client organizations are
managed business records, while only explicitly authorized Kybern workers use
the operational application.

CMP may separately introduce a client portal at launch or later. If it does,
CMP owns or federates the human and service credentials used by those external
organization members. Organizations themselves do not authenticate. That
client-access choice does not make client identities part of Kybern Platform
V2 and does not permit CMP to share Kybern Identity tables.

Kybern staff nevertheless need one account across the Kybern platform and
future internal products. V2 must distinguish a human identity from a working
relationship, coarse application entry from resource-specific authority, and
shared authentication from shared product storage.

## Decision

### Identity and workforce are separate facts

Identity continues to own the stable Kybern user, credentials, authentication,
sessions, account status, roles, and namespaced permissions.

A new Workforce module owns whether and how that user currently works for
Kybern. It records the worker lifecycle and memberships in Kybern business
arms. It does not duplicate the person's email, password, sessions, or product
profiles. A person may hold several concurrent arm memberships and may retain
their Identity account after one working relationship or assignment ends.

The initial worker relationships are employee and contractor. Academy
instructor, consulting, contracting, and staffing participation are not
mutually exclusive Identity user types.

### Product entry is coarse and explicitly granted

Working for Kybern does not automatically grant access to every internal
product. Identity's existing namespaced role and permission catalogue is the
coarse application-entry mechanism. A future CMP integration may evaluate a
stable permission such as `cmp.access`, but no CMP role, permission, endpoint,
or database object is added to V2 until the independent product publishes its
integration contract.

Granting internal-product entry must require an active Workforce relationship
and an explicit, auditable authorization grant. Suspending or ending that
relationship removes staff-only application authority without deleting the
Identity user or unrelated Academy, alumni, or other product records.

### Resource authorization remains in the independent product

CMP owns its client organizations, engagements, projects, environments,
infrastructure records, and project assignments. Roles such as lead engineer,
engineer, reviewer, and engagement manager are scoped to CMP resources and are
not global Identity roles.

Identity may prove that a caller is an authenticated Kybern user and has a
coarse CMP-entry permission. CMP must still decide which client, project, and
operation that caller may access. A platform administrator receives no implied
access to client infrastructure.

### Federation uses a versioned protocol contract

CMP must not read the `auth` or future `workforce` schemas, reuse browser
session cookies, or call password-verification internals. When CMP integration
begins, Kybern Identity and CMP will publish a new versioned contract using a
standards-based federation flow such as OAuth 2.0 Authorization Code with PKCE
and OpenID Connect.

The contract must use an explicit CMP audience, short-lived signed tokens,
published verification keys, issuer validation, and auditable provisioning and
deprovisioning. Tokens carry only stable identity and coarse application
authority; changing client/project assignments remain CMP-owned state and are
not copied into long-lived claims.

First-party Kybern browser applications continue using the opaque session
architecture in ADR-0007. Federation is a separate credential and transport
boundary rather than an exception to that browser policy.

### External organization access remains CMP-owned

CMP may model organizations and organization memberships from its first
release so external access can be enabled without restructuring client data.
If CMP permits external client access, it owns the external account or identity
provider integration, invitation policy, tenant membership, and authorization.
Kybern Identity is the authority only for Kybern workforce SSO unless a later
cross-product decision explicitly broadens it.

## Consequences

- V2 gains a Workforce domain without becoming an HR, payroll, CRM, or project
  delivery system.
- One Identity user can be a student, alumnus, instructor, employee, or
  contractor through independent, time-bounded relationships.
- Staff status and internal-product access can be revoked independently.
- CMP remains independently deployable and can be transferred to a dedicated
  team without database coupling to `kybern-api`.
- Client/project authorization changes take effect from CMP-owned state rather
  than waiting for a Kybern Identity token to expire.
- Migration cannot infer workforce status solely from a V1 administrator or
  instructor role; workforce records need an explicit authoritative source or
  reviewed mapping.
- OPS must preserve separate trust boundaries, secrets, audiences, service
  identities, and data stores for independent products.
- Implementing federation, CMP permissions, or external client authentication
  requires a consumer-specific architecture and threat review.
- Deployment, revocation, privacy, and incident controls for that future
  contract are maintained in the
  [independent-product trust-boundary runbook](../operations/independent-product-trust-boundary.md).

## Rejected alternatives

### Store staff type on `auth.users`

Rejected because a person can hold several simultaneous and time-bounded
relationships. Identity account status is not employment or assignment state.

### Give every worker access to CMP

Rejected because least privilege requires an explicit product grant. Many
Kybern workers do not need access to client infrastructure.

### Put client/project roles in Identity

Rejected because resource assignments change independently, belong to CMP,
and would couple Kybern Identity to another product's business model.

### Share Identity or Workforce database tables with CMP

Rejected because it breaks independent deployment and ownership, bypasses
versioned contracts, and expands the effect of schema and credential failures.

### Implement the full CMP integration in V2 now

Rejected because CMP remains out of scope. V2 implements only the Workforce
foundation that Kybern itself needs and records the contract CMP must later
consume.

## Implementation sequence

- WFM-002 defines the Workforce member, arm-membership, lifecycle, and coarse
  product-access invariants.
- WFM-003 creates the reversible `workforce` schema migrations.
- WFM-004 implements Workforce repositories and lifecycle use cases.
- WFM-005 integrates staff invitations and auditable application-access
  administration with Identity through narrow ports.
- WFM-006 publishes the Workforce administration HTTP and OpenAPI contracts.
- WFM-007 adds Workforce events, telemetry, PostgreSQL integration coverage,
  and end-to-end onboarding and offboarding tests.
- A future CMP-owned decision defines the concrete federation and external
  organization authentication contracts before either product implements them.
