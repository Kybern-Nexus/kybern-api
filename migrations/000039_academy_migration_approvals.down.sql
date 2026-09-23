BEGIN;
DROP TABLE academy.migration_approvals;
DROP FUNCTION academy.protect_migration_approval();
DELETE FROM auth.permissions WHERE permission_key='academy.legacy_approval.record';
COMMIT;
