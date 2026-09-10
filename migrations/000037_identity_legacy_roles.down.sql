BEGIN;
DROP TABLE auth.legacy_role_import_receipts;
DELETE FROM auth.permissions WHERE permission_key='identity.legacy_roles.apply';
COMMIT;
