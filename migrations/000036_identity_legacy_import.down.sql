BEGIN;
DROP TABLE auth.legacy_import_receipts;
DROP FUNCTION auth.protect_legacy_import_receipt();
DELETE FROM auth.permissions WHERE permission_key='identity.legacy_import.apply';
COMMIT;
