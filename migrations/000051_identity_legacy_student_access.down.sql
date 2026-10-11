BEGIN;
DELETE FROM auth.role_permissions WHERE permission_id IN
    (SELECT id FROM auth.permissions WHERE permission_key='identity.legacy_student_access.apply');
DELETE FROM auth.permissions WHERE permission_key='identity.legacy_student_access.apply';
COMMIT;
