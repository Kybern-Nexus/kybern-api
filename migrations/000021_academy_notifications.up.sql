BEGIN;

CREATE TABLE academy.notifications (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    source_event_id UUID NOT NULL,
    recipient_user_id UUID NOT NULL,
    actor_user_id UUID,
    category TEXT NOT NULL,
    kind TEXT NOT NULL,
    course_id UUID REFERENCES academy.courses (id) ON DELETE RESTRICT,
    subject_type TEXT NOT NULL,
    subject_id UUID NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    read_at TIMESTAMPTZ,
    expires_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT notifications_event_recipient_kind_subject_key UNIQUE (source_event_id, recipient_user_id, kind, subject_id),
    CONSTRAINT notifications_actor_check CHECK (actor_user_id IS NULL OR actor_user_id <> recipient_user_id),
    CONSTRAINT notifications_category_check CHECK (category IN ('course_updates','coursework','discussions')),
    CONSTRAINT notifications_kind_check CHECK (kind IN (
        'enrollment_activated','instructor_assigned','curriculum_reviewed',
        'session_scheduled','session_rescheduled','session_cancelled','recording_published',
        'assignment_created','assignment_graded','lab_published','lab_reviewed','lab_winner',
        'discussion_reply','discussion_mention','discussion_reaction','discussion_endorsement'
    )),
    CONSTRAINT notifications_subject_type_check CHECK (subject_type IN (
        'enrollment','course','curriculum_version','session','assignment','assignment_submission',
        'lab','lab_submission','discussion_thread'
    )),
    CONSTRAINT notifications_timeline_check CHECK (
        expires_at > created_at
        AND expires_at <= created_at + INTERVAL '365 days'
        AND (read_at IS NULL OR read_at BETWEEN created_at AND expires_at)
    )
);

CREATE INDEX idx_notifications_recipient_history ON academy.notifications (recipient_user_id, created_at DESC, id DESC);
CREATE INDEX idx_notifications_recipient_unread ON academy.notifications (recipient_user_id, created_at DESC, id DESC) WHERE read_at IS NULL;
CREATE INDEX idx_notifications_expiry ON academy.notifications (expires_at, id);

CREATE TABLE academy.notification_preferences (
    user_id UUID PRIMARY KEY,
    course_updates_in_app BOOLEAN NOT NULL DEFAULT TRUE,
    course_updates_email BOOLEAN NOT NULL DEFAULT FALSE,
    coursework_in_app BOOLEAN NOT NULL DEFAULT TRUE,
    coursework_email BOOLEAN NOT NULL DEFAULT FALSE,
    discussions_in_app BOOLEAN NOT NULL DEFAULT TRUE,
    discussions_email BOOLEAN NOT NULL DEFAULT FALSE,
    version INTEGER NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT notification_preferences_version_check CHECK (version >= 1)
);

CREATE FUNCTION academy.enforce_notification_read_state() RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.id<>OLD.id OR NEW.source_event_id<>OLD.source_event_id OR NEW.recipient_user_id<>OLD.recipient_user_id
       OR NEW.actor_user_id IS DISTINCT FROM OLD.actor_user_id OR NEW.category<>OLD.category OR NEW.kind<>OLD.kind
       OR NEW.course_id IS DISTINCT FROM OLD.course_id OR NEW.subject_type<>OLD.subject_type OR NEW.subject_id<>OLD.subject_id
       OR NEW.created_at<>OLD.created_at OR NEW.expires_at<>OLD.expires_at
       OR OLD.read_at IS NOT NULL OR NEW.read_at IS NULL THEN
        RAISE EXCEPTION USING ERRCODE='23514', CONSTRAINT='notifications_read_state_check', MESSAGE='notification identity is immutable and may be marked read once';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER notifications_read_state_check BEFORE UPDATE ON academy.notifications FOR EACH ROW EXECUTE FUNCTION academy.enforce_notification_read_state();

CREATE FUNCTION academy.enforce_notification_preference_update() RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.user_id<>OLD.user_id OR NEW.version<>OLD.version+1 OR NEW.updated_at<=OLD.updated_at THEN
        RAISE EXCEPTION USING ERRCODE='23514', CONSTRAINT='notification_preferences_update_check', MESSAGE='preference identity is immutable and updates require the next version';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER notification_preferences_update_check BEFORE UPDATE ON academy.notification_preferences FOR EACH ROW EXECUTE FUNCTION academy.enforce_notification_preference_update();

COMMIT;
