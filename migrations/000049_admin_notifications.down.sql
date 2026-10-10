BEGIN;
DROP TABLE admin.notifications;
DROP FUNCTION admin.protect_notification();
DELETE FROM auth.role_permissions WHERE permission_id IN(SELECT id FROM auth.permissions WHERE permission_key='admin.notification.read');
DELETE FROM auth.permissions WHERE permission_key='admin.notification.read';
COMMIT;
