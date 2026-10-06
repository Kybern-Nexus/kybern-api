BEGIN;
DELETE FROM auth.role_permissions rp USING auth.permissions p
WHERE rp.permission_id=p.id AND p.permission_key='academy.legacy_enrollment.apply';
DELETE FROM auth.permissions WHERE permission_key='academy.legacy_enrollment.apply';
COMMIT;
