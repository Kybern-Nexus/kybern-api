#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
exec 9>.deploy.lock
flock -n 9 || { echo "A deployment/backup is already running." >&2; exit 1; }
mkdir -p backups
chmod 700 backups
backup="backups/postgres-$(date -u +%Y%m%dT%H%M%SZ).dump"
(umask 077; docker compose exec -T postgres pg_dump -U kybern_staging -d kybern_v2_staging -Fc > "$backup")
aws s3 cp "$backup" "s3://kybern-v2-backups-staging-251478238597/postgres/$(basename "$backup")" --region eu-west-1 --sse AES256 --only-show-errors
echo "Staging database backup uploaded."
