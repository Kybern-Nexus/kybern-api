# EC2 staging alongside V1

Target: ubuntu@18.203.162.96, shared t3.medium, existing Nginx/Certbot/Docker.
Existing V1 port 8080 and all current Nginx site files remain unchanged.
V2 publishes only 127.0.0.1:8180 (API), :3100 (Academy), :3101 (Admin).
PostgreSQL/Redis have no host ports and use an internal Compose network.
The Compose project is kybern-v2-staging, isolated from the existing ubuntu project.

All AWS resources belong to the separate kybern-infra Terraform repository.
Cloudflare DNS records are operator-managed until its IaC access is configured.

## Prepare

1. Review/apply kybern-infra bootstrap and staging plans.
2. Configure GitHub environment staging for each application repository:
   main-only deployments and AWS_STAGING_PUBLISH_ROLE_ARN from Terraform.
   Publishing is manual and requires successful CI for the exact main commit.
   Required reviewers are unavailable under the current GitHub billing plan;
   enable that protection when supported.
3. Merge Dockerfile/config/workflow changes and dispatch Publish staging image on main.
4. Install AWS CLI on the EC2 host; ECR pulls and backups use its existing instance role
   with the additive Terraform-managed V2 policy. Do not add static AWS keys.
5. Install these deployment files into /opt/kybern-v2-staging. Copy .env.example
   to .env, set the three published image tags and generate a new hex database password.
   Populate api.env using api.env.example and chmod both runtime files to 600.
   Configure Resend, verified From address, a Paystack sk_test_ key and the staging
   upload bucket. Never use production payment keys or production uploads.
6. Store these configuration values in the Terraform-created staging Secrets
   Manager records outside Terraform. Secret values must not enter tfvars/state/Git.

App public URLs are built into frontend images; changing them requires a rebuild.
Total configured V2 memory limits are about 2.25 GB, leaving room for the host/V1.
Monitor shared-host pressure; builds run in CI, not on EC2. Containers accessing
S3 must be checked against the existing instance metadata policy before uploads
are declared ready. No shared EC2 metadata setting is changed by these files.

## HTTPS

Point all three agreed staging A records at the EC2 IP. For initial issuance,
DNS-only Cloudflare records simplify HTTP-01 validation. Create the ACME webroot
/var/www/kybern-v2-acme and install nginx-acme.conf as a NEW site, then run
nginx -t before reloading. Obtain a certificate without editing existing V1 sites:

```sh
sudo certbot certonly --webroot -w /var/www/kybern-v2-acme \
  --cert-name kybern-v2-staging \
  -d academy-staging.kybernnexus.com \
  -d admin-staging.kybernnexus.com \
  -d api-staging.kybernnexus.com
```

Replace ONLY the new staging site with nginx.conf after issuance, run nginx -t,
and reload. If Cloudflare proxying is enabled, use Full (strict); disable caching
for staging/authenticated routes. Keep ports 22/80/443 only. noindex is discovery
control, not authorization. Product access remains enforced by the API.

## Deploy and operate

Run bash deploy.sh on the host. It verifies config, pulls immutable images,
starts data services, uploads a pre-migration dump, stops V2 API/worker, runs the
migration job, and starts V2. Migration failure leaves V2 stopped and V1 running.
A worker restart policy does not prove notification delivery; verify actual
worker processing during acceptance. Install backup.service and backup.timer as
kybern-v2-staging-backup.service and kybern-v2-staging-backup.timer under
/etc/systemd/system, then enable the timer. It runs daily at 03:30 UTC and catches
up after downtime. Retain backups outside EC2. Local dumps require periodic retention review on this 30 GB
host. Complete an isolated restore rehearsal before relying on backups.

A fresh database also needs an explicitly authorized initial administrator and
active Workforce relationship. Existing seed-admin/bootstrap-admin-workforce
commands are DEVELOPMENT-ONLY and must not be bypassed for staging. Use the dedicated bootstrap-staging-admin command with --confirm-staging and an
explicit employee/contractor relationship. It refuses other databases, existing
admin accounts and existing email records. The account and Workforce events commit
in one transaction. No production or local test users are imported.

## Rollback / cleanup

Save previous .env image tags securely before deployment. Revert image tags only
when the deployed schema is backward compatible. For incompatible schema changes,
stop V2 and restore a reviewed database snapshot rather than automatically running
down migrations. V1 files/volumes are not part of this procedure.

Ordinary shutdown uses docker compose down and keeps the data volume. Removing
volumes/data needs explicit approval. Do not use docker system prune --volumes
on this shared host. Clean up staging AWS resources through Terraform after
backup/retention review. No generic destructive cleanup command is provided.
