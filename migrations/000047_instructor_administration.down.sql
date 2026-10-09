BEGIN;
DELETE FROM auth.role_permissions rp USING auth.roles r,auth.permissions p
WHERE rp.role_id=r.id AND rp.permission_id=p.id AND r.role_key='platform.admin' AND p.permission_key='academy.instructor.administer';
DELETE FROM auth.permissions WHERE permission_key='academy.instructor.administer';
COMMIT;
