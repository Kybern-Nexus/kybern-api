BEGIN;
DROP TABLE workforce.legacy_arm_import_receipts;
DROP TABLE workforce.legacy_import_receipts;
DROP FUNCTION workforce.protect_legacy_import_receipt();
DELETE FROM auth.permissions WHERE permission_key='workforce.legacy_import.apply';
COMMIT;
