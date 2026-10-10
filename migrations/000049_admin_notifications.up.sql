BEGIN;
CREATE TABLE admin.notifications (
 id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
 source_event_id UUID NOT NULL,
 recipient_user_id UUID NOT NULL,
 category TEXT NOT NULL CHECK(category IN ('academy','people','consulting')),
 kind TEXT NOT NULL CHECK(kind IN ('curriculum_submitted','session_rescheduled','session_cancelled','instructor_invitation_accepted','staff_status_changed','consulting_enquiry')),
 subject_id UUID NOT NULL,
 required_permission TEXT NOT NULL CHECK(required_permission IN ('academy.curriculum.review','academy.course.administer','academy.instructor.administer','workforce.member.manage','consulting.lead.manage')),
 created_at TIMESTAMPTZ NOT NULL,
 read_at TIMESTAMPTZ,
 expires_at TIMESTAMPTZ NOT NULL,
 CHECK(expires_at>created_at AND (read_at IS NULL OR read_at>=created_at)),
 UNIQUE(source_event_id,recipient_user_id,kind,subject_id)
);
CREATE INDEX admin_notifications_inbox ON admin.notifications(recipient_user_id,created_at DESC,id DESC);
CREATE INDEX admin_notifications_unread ON admin.notifications(recipient_user_id,required_permission,expires_at) WHERE read_at IS NULL;
CREATE FUNCTION admin.protect_notification() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF (to_jsonb(NEW)-'read_at') IS DISTINCT FROM (to_jsonb(OLD)-'read_at') OR (OLD.read_at IS NOT NULL AND NEW.read_at IS DISTINCT FROM OLD.read_at) THEN
  RAISE EXCEPTION 'notification content and read history are immutable';
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER protect_notification BEFORE UPDATE ON admin.notifications FOR EACH ROW EXECUTE FUNCTION admin.protect_notification();
INSERT INTO auth.permissions(permission_key,name,description) VALUES('admin.notification.read','Read own admin notifications','Read and mark personal operational notifications.') ON CONFLICT(permission_key) DO NOTHING;
INSERT INTO auth.role_permissions(role_id,permission_id,granted_at) SELECT r.id,p.id,NOW() FROM auth.roles r CROSS JOIN auth.permissions p WHERE r.role_key='platform.admin' AND p.permission_key='admin.notification.read' ON CONFLICT DO NOTHING;
COMMIT;
