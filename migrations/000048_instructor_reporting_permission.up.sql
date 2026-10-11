BEGIN;

-- Instructor course reports already enforce an active exact-course assignment.
-- The standard teaching role must carry the permission needed to enter that check.
INSERT INTO auth.role_permissions (role_id, permission_id, granted_at)
SELECT r.id, p.id, NOW()
FROM auth.roles r
CROSS JOIN auth.permissions p
WHERE r.role_key = 'academy.instructor'
  AND p.permission_key = 'academy.reporting.read'
ON CONFLICT (role_id, permission_id) DO NOTHING;

COMMIT;
