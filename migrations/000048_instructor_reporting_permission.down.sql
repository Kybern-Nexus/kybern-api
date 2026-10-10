BEGIN;

DELETE FROM auth.role_permissions rp
USING auth.roles r, auth.permissions p
WHERE rp.role_id = r.id AND rp.permission_id = p.id
  AND r.role_key = 'academy.instructor'
  AND p.permission_key = 'academy.reporting.read';

COMMIT;
