# Initial V2 staging release — 2026-10-11

## Running environment

- Academy: https://academy-staging.kybernnexus.com
- Admin: https://admin-staging.kybernnexus.com
- API: https://api-staging.kybernnexus.com
- EC2: existing shared instance i-0fe6970fb3883a839, eu-west-1.
- Compose project: kybern-v2-staging under /opt/kybern-v2-staging.
- Fresh V2 database at schema 53, dirty=false. No V1 data imported.
- PostgreSQL/Redis have no host ports. App bindings are loopback 8180/3100/3101.
- Existing V1 containers and existing Nginx site files were preserved.

Terraform code is in the private Kybern-Nexus/kybern-infra repository. Its
bootstrap and staging state use encrypted/versioned S3 storage and native locks.
Both applies were reviewed: seven bootstrap and 29 staging additions, with no
replacements or deletions. Application secret values are outside Terraform.

## Initial image tags and manifest digests

Registry: 251478238597.dkr.ecr.eu-west-1.amazonaws.com

| Repository | Immutable tag | Manifest digest |
|---|---|---|
| kybern-v2-staging-api | sha-2f8090c-bootstrap-20261011 | sha256:57dac7f7aa685ed2a87f12519686a58db723805e56c87bd7c9dc349a4fdc02f5 |
| kybern-v2-staging-academy | sha-6ba6ab1-bootstrap-20261011 | sha256:f9c5530f4c0f76ab0bd9a7a251c28a0f78aaa83897b6364f90bd3c909a1e3b6c |
| kybern-v2-staging-admin | sha-d0b5585-bootstrap-20261011 | sha256:5746f1d8f392ef570cea5c6115066e55afc18bb505a80fbf845049f46fa314af |

The first release was built and published locally. Future publishing workflows
use GitHub OIDC, a main-only staging environment and successful CI for the exact
commit. Those workflow PRs require merge before dispatch. GitHub rejected
required-reviewer protection under the current billing plan; publishing remains
manual, but that additional approval gate is not enforced.

## Recorded checks

- All six staging containers running; API, database, Redis and frontend health
  checks passed. Worker processed outbox events.
- Credentialed CORS checks passed for both staging frontend origins.
- Academy homepage, both login pages and API readiness returned HTTPS 200 with
  noindex headers. Admin login rendered in the browser.
- First administrator created with an active employee relationship.
- Login and auth/me returned mustChangePassword=true. Product access returned
  PASSWORD_CHANGE_REQUIRED before replacement. CSRF-protected logout returned 204.
- Actual private S3 adapter Put/Head/Get and metadata checks passed inside the
  API container using the instance role, with a synthetic document containing
  no personal data. The synthetic object remains under assignments/staging-acceptance/.
- Pre-migration and scheduled backup uploads succeeded. Daily timer runs at
  03:30 UTC with a five-minute randomized delay and missed-run catch-up.
- A downloaded S3 backup restored into the separate kybern_v2_restore_review
  database at schema 53, dirty=false, with one account and one Workforce member.
  The review database and protected downloaded dump are retained for review;
  they are not application data sources.
- Terraform validation CI and all three application PR CI checks passed.

## Remaining acceptance and operating work

The account owner must replace the temporary password. Its initial credential
is in the ignored, mode-600 deploy/staging/bootstrap.env file; it must not be
copied into tickets or PRs. Remove retained bootstrap artifacts after successful
password replacement through a reviewed cleanup.

Resend, Paystack test payments and the dedicated staging upload bucket are
configured. Live invitation/email inbox acceptance, the full paid learner journey
and learner/instructor assignment document preview still need team acceptance.
The storage probe establishes adapter/role connectivity, not the entire learner flow.

Review Cloudflare Full (strict), authenticated-route cache rules, operational
alerts, log/backup retention and shared-host capacity. No production cutover,
V1 migration rehearsal, or production recovery readiness is claimed.
