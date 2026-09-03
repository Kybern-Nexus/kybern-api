# Independent Product Trust Boundary

## Purpose

This runbook records the deployment and incident controls that must exist
before an independently deployed product such as CMP trusts Kybern Identity
for Kybern workforce sign-in. It does not implement CMP or place CMP-owned
users, organizations, projects, or authorization data in Kybern Platform V2.

## Authority split

- Kybern Identity authenticates Kybern people and owns credentials, account
  state, federation consent, and coarse namespaced product-entry permission.
- Workforce owns the Kybern working relationship and business-arm membership.
  Only an active member is eligible for staff-only product entry.
- The independent product owns organizations, external client identities,
  client/project assignments, environments, and every resource/action
  authorization decision.
- Neither system reads the other's database, shares encryption keys, accepts
  the other's browser cookie, or treats network location as authorization.

## Federation deployment controls

Before enabling a consumer, its reviewed versioned federation contract must
define all of the following:

1. A unique issuer and consumer audience. A token for another Kybern product
   is rejected even when its signature is valid.
2. OAuth 2.0 Authorization Code with PKCE and OpenID Connect (or a later
   explicitly reviewed standards-based equivalent), with exact redirect URI
   registration and state/nonce verification.
3. Short-lived signed tokens containing only a stable subject, the explicit
   audience, issuer, timestamps, and coarse application authority. Client and
   project assignments are never copied into long-lived claims.
4. Published verification keys, overlapping key rotation, cached-key expiry,
   an emergency revocation path, and separate signing material per environment.
5. A consumer-owned server session after federation. Kybern's opaque browser
   session and CSRF cookie are never forwarded to or interpreted by the
   independent product.
6. Explicit service identities, least-privilege network rules, TLS, separate
   databases, separate backups, and independently rotatable secrets.

## Provisioning and revocation

- Product entry requires both an active Workforce member and the explicit
  Identity permission at issuance time. Neither fact grants product-resource
  access.
- The consumer creates or reconciles a local workforce principal by stable
  subject, never by mutable email address.
- Workforce suspension/offboarding and Identity permission changes publish
  identifier-only events. Consumers must process by event ID idempotently and
  revoke local sessions/access fail-closed.
- Because delivery is asynchronous, the consumer also validates coarse access
  during sign-in and at sensitive reauthorization boundaries. Incident owners
  must be able to revoke consumer sessions without changing Kybern credentials.
- External organization members, if CMP supports them, use CMP-owned accounts
  or federation. They are not silently provisioned into Kybern Identity or
  Workforce.

## Observability and privacy

Both sides correlate requests with trace IDs and record only allow-listed
operation, outcome, and reason values plus stable identifiers. Logs, metrics,
traces, and events must not contain passwords, one-time tokens, cookies,
authorization codes, raw access/refresh tokens, email addresses, client
secrets, infrastructure credentials, or unrestricted provider errors.

Required alerts include repeated federation denial, invalid issuer/audience or
signature, key-refresh failure, revocation-consumer lag, and unavailable
authorization dependencies. Metrics labels must remain bounded and must not use
user, organization, project, email, or trace identifiers.

## Incident and change checklist

- Identify whether Identity, Workforce, federation transport, or the consumer's
  resource authorization is the failing authority before changing access.
- Revoke affected consumer sessions and coarse grants independently; do not
  disable unrelated Academy/student access unless the Identity account itself
  is compromised.
- Rotate the smallest affected secret/key boundary and retain overlap needed
  for safe verification-key rollout.
- Reconcile missed lifecycle/access events by stable IDs after recovery before
  reopening access.
- Threat-review every new consumer, audience, external identity source, token
  claim, or cross-product data exchange. Update ADR-0008 and this runbook when
  an ownership or trust boundary changes.
