BEGIN;
DELETE FROM auth.role_permissions WHERE permission_id IN
    (SELECT id FROM auth.permissions WHERE permission_key='academy.legacy_application.apply');
DELETE FROM auth.permissions WHERE permission_key='academy.legacy_application.apply';
COMMIT;
