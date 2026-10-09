BEGIN;
INSERT INTO auth.permissions(permission_key,name,description)
VALUES ('academy.instructor.administer','Administer instructors','Read instructor identity references, manage course staffing and revoke instructor access.')
ON CONFLICT(permission_key) DO NOTHING;
INSERT INTO auth.role_permissions(role_id,permission_id,granted_at)
SELECT r.id,p.id,now() FROM auth.roles r CROSS JOIN auth.permissions p
WHERE r.role_key='platform.admin' AND p.permission_key='academy.instructor.administer'
ON CONFLICT(role_id,permission_id) DO NOTHING;
COMMIT;
