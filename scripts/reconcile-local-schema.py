#!/usr/bin/env python3
"""One-time, guarded repair of the unpublished local 41–43 migration collision.
No V1 imports, account changes, migration force, or data deletion.
"""
import argparse
import hashlib
import os
from pathlib import Path
import subprocess
from urllib.parse import urlparse, unquote, parse_qs
import zlib

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument('--apply', action='store_true', help='Back up and repair the recognized local database')
parser.add_argument('--backup-dir', required=True, type=Path, help='Private absolute directory outside the repository')
args = parser.parse_args()
repo = Path(__file__).resolve().parent.parent
dsn = os.environ.get('DATABASE_URL', '')
url = urlparse(dsn)
if os.environ.get('APP_ENV') != 'development' or url.hostname not in ('localhost', '127.0.0.1', '::1') or url.path != '/kybern_v2':
    parser.error('requires APP_ENV=development and a loopback DATABASE_URL naming kybern_v2')
if not args.apply:
    parser.error('explicit --apply is required; read docs/migration/local-schema-reconciliation.md first')
backup = args.backup_dir
if not backup.is_absolute() or backup.is_symlink() or backup.resolve().is_relative_to(repo):
    parser.error('backup directory must be absolute, outside the repository, and not a symlink')
backup.mkdir(mode=0o700, parents=True, exist_ok=True)
if backup.stat().st_mode & 0o077:
    parser.error('backup directory must have mode 0700')
query = parse_qs(url.query)
if set(query) - {'sslmode'}:
    parser.error('unsupported connection options; use a loopback URL with sslmode only')
env = dict(os.environ, PGDATABASE='kybern_v2', PGHOST=url.hostname,
           PGPORT=str(url.port or 5432), PGUSER=unquote(url.username or ''),
           PGPASSWORD=unquote(url.password or ''), PGSSLMODE=query.get('sslmode', ['prefer'])[0],
           PGCONNECT_TIMEOUT='10')

def run(command, **kwargs):
    result = subprocess.run(command, env=env, capture_output=True, **kwargs)
    if result.returncode:
        # SQL errors can contain private row values; retain them privately only.
        path = backup / 'repair-error.log'
        fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)
        with os.fdopen(fd, 'wb') as output:
            output.write(result.stderr)
        raise SystemExit('Operation failed. Database transaction was not committed. Inspect the private repair-error.log.')
    return result.stdout

psql = ['psql', '-X', '-v', 'ON_ERROR_STOP=1', '-A', '-t']
state = run(psql + ['-c', "SELECT current_database() || ':' || version || ':' || dirty FROM public.schema_migrations"]).decode().strip()
if state != 'kybern_v2:43:false':
    raise SystemExit('Refusing repair: expected the reviewed clean local version 43.')

# An immutable, private, pre-change backup. Never replace an earlier dump.
fd = os.open(backup / 'before-reconciliation.dump', os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
with os.fdopen(fd, 'wb') as output:
    result = subprocess.run(['pg_dump', '--format=custom', '--no-owner', '--no-acl'], env=env, stdout=output, stderr=subprocess.PIPE)
if result.returncode:
    raise SystemExit('Backup failed; database left unchanged. Choose a new backup directory before retrying.')
run(['pg_restore', '--list', str(backup / 'before-reconciliation.dump')])

# Same advisory-lock key as golang-migrate's pgx driver.
lock = (zlib.crc32(b'public\x00schema_migrations\x00kybern_v2') * 1486364155) & 0xffffffff
sql = f'''BEGIN;
SET LOCAL lock_timeout = '10s';
SET LOCAL statement_timeout = '120s';
SELECT pg_advisory_xact_lock({lock}::bigint);
LOCK TABLE public.schema_migrations IN ACCESS EXCLUSIVE MODE;
DO $guard$
BEGIN
 IF (SELECT count(*) FROM public.schema_migrations) <> 1
 OR NOT EXISTS(SELECT 1 FROM public.schema_migrations WHERE version=43 AND NOT dirty)
 OR current_database() <> 'kybern_v2'
 OR to_regclass('academy.legacy_enrollment_receipts') IS NOT NULL
 OR to_regclass('billing.legacy_installment_receipts') IS NOT NULL
 OR to_regclass('academy.legacy_installment_enrollment_receipts') IS NOT NULL
 OR EXISTS(SELECT 1 FROM auth.permissions WHERE permission_key='academy.legacy_enrollment.apply')
 OR NOT EXISTS(SELECT 1 FROM auth.permissions p JOIN auth.role_permissions rp ON rp.permission_id=p.id
  JOIN auth.roles r ON r.id=rp.role_id WHERE r.role_key='platform.admin' AND p.permission_key='academy.instructor.administer')
 THEN RAISE EXCEPTION 'Unrecognized local migration history; refusing repair'; END IF;
END $guard$;
'''
# Confirm the old reporting view exactly matches the relocated definition.
view_sql = next((repo / 'migrations').glob('000045*.up.sql')).read_text().strip()
view_sql = view_sql.removeprefix('BEGIN;') if view_sql.startswith('BEGIN;') else view_sql
start = view_sql.index('CREATE OR REPLACE VIEW')
view_sql = view_sql[start:].removesuffix('COMMIT;').strip()
view_sql = view_sql.replace('CREATE OR REPLACE VIEW academy.enrollment_administration_reports_v1', 'CREATE TEMP VIEW expected_local_reporting', 1)
sql += view_sql + '''
DO $view$
BEGIN
 IF pg_get_viewdef('academy.enrollment_administration_reports_v1'::regclass) IS DISTINCT FROM
    pg_get_viewdef('pg_temp.expected_local_reporting'::regclass)
 THEN RAISE EXCEPTION 'Local reporting definition differs from reviewed history'; END IF;
END $view$;
DROP VIEW expected_local_reporting;
-- Hold writes and fingerprint every existing domain table without exporting its values.
CREATE TEMP TABLE before_rows(relation text PRIMARY KEY, digest text) ON COMMIT DROP;
DO $fingerprint$
DECLARE item record; digest text;
BEGIN
 FOR item IN SELECT schemaname, tablename FROM pg_tables
 WHERE schemaname IN ('academy','auth','billing','workforce','consulting','content','admin','shared')
 ORDER BY schemaname,tablename LOOP
  EXECUTE format('LOCK TABLE %I.%I IN SHARE ROW EXCLUSIVE MODE',item.schemaname,item.tablename);
  IF item.schemaname='auth' AND item.tablename='permissions' THEN CONTINUE; END IF;
  EXECUTE format('SELECT md5(coalesce(string_agg(row_hash, %L ORDER BY row_hash), %L)) FROM (SELECT md5(row_to_json(t)::text) AS row_hash FROM %I.%I t) hashes', '', '', item.schemaname,item.tablename) INTO digest;
  INSERT INTO before_rows VALUES(format('%I.%I',item.schemaname,item.tablename),digest);
 END LOOP;
END $fingerprint$;
'''
for version in range(41, 48):
    files = list((repo / 'migrations').glob(f'{version:06d}_*.up.sql'))
    if len(files) != 1:
        raise SystemExit('Expected one canonical migration per version; no SQL applied.')
    body = files[0].read_text().strip()
    # Remove only outer transaction lines; preserve PL/pgSQL BEGIN blocks.
    lines = body.splitlines()
    begin = next(i for i, line in enumerate(lines) if line.strip() == 'BEGIN;')
    if lines[-1].strip() != 'COMMIT;':
        raise SystemExit('Unexpected migration wrapper; no SQL applied.')
    sql += '\n' + '\n'.join(lines[:begin] + lines[begin+1:-1]) + '\n'
sql += '''
DO $verify$
DECLARE item record; digest text;
BEGIN
 FOR item IN SELECT * FROM before_rows LOOP
  EXECUTE format('SELECT md5(coalesce(string_agg(row_hash, %L ORDER BY row_hash), %L)) FROM (SELECT md5(row_to_json(t)::text) AS row_hash FROM %s t) hashes', '', '', item.relation) INTO digest;
  IF digest IS DISTINCT FROM item.digest THEN RAISE EXCEPTION 'Existing domain rows changed; refusing commit'; END IF;
 END LOOP;
 IF EXISTS(SELECT 1 FROM auth.role_permissions rp JOIN auth.permissions p ON p.id=rp.permission_id
 WHERE p.permission_key='academy.legacy_enrollment.apply') THEN RAISE EXCEPTION 'Migration apply authority must remain unassigned'; END IF;
END $verify$;
UPDATE public.schema_migrations SET version=47,dirty=false WHERE version=43 AND NOT dirty;
COMMIT;
SELECT 'reconciled:' || version || ':dirty=' || dirty FROM public.schema_migrations;
'''
run(psql, input=sql.encode())
digest = hashlib.sha256((backup / 'before-reconciliation.dump').read_bytes()).hexdigest()
(backup / 'receipt.txt').write_text('Local old-43 -> canonical-47\nExisting domain rows unchanged (auth.permissions adds migration key).\nBackup SHA256: ' + digest + '\n')
os.chmod(backup / 'receipt.txt', 0o600)
print('Reconciled local database to canonical version 47, clean. Existing domain rows unchanged. Backup and receipt retained privately.')
