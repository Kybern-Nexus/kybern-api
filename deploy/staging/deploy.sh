#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
# Serializes releases on the shared host. No existing V1 Compose project is touched.
exec 9>.deploy.lock
flock -n 9 || { echo "A staging deployment is already running." >&2; exit 1; }
[[ -f .env && -f api.env ]] || { echo "Configure staging .env and api.env first." >&2; exit 1; }
[[ "$(stat -c '%a' api.env)" == "600" ]] || { echo "api.env must have permissions 600." >&2; exit 1; }
# Validate without printing the interpolated secrets.
docker compose config --quiet
docker compose pull api worker academy admin migrate postgres redis
docker compose up -d --wait postgres redis
# Archive the current database before any schema changes. A backup failure blocks deployment.
mkdir -p backups
chmod 700 backups
backup="backups/predeploy-$(date -u +%Y%m%dT%H%M%SZ).dump"
(umask 077; docker compose exec -T postgres pg_dump -U kybern_staging -d kybern_v2_staging -Fc > "$backup")
aws s3 cp "$backup" "s3://kybern-v2-backups-staging-251478238597/postgres/$(basename "$backup")" --region eu-west-1 --sse AES256 --only-show-errors
# This affects V2 only, preventing workers from racing schema changes.
docker compose stop api worker || true
docker compose --profile tools run --rm migrate
docker compose up -d --wait api academy admin
docker compose up -d worker
curl --fail --silent --output /dev/null http://127.0.0.1:8180/readyz
curl --fail --silent --output /dev/null http://127.0.0.1:3100/login
curl --fail --silent --output /dev/null http://127.0.0.1:3101/login
echo "V2 staging containers are ready. Review public HTTPS routes before inviting testers."
