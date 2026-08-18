BEGIN;

ALTER TABLE academy.enrollments
    ADD CONSTRAINT enrollments_id_course_user_key
    UNIQUE (id, course_id, user_id);

CREATE TABLE academy.attendance_records (
    id UUID PRIMARY KEY,
    session_id UUID NOT NULL,
    enrollment_id UUID NOT NULL,
    course_id UUID NOT NULL,
    user_id UUID NOT NULL,
    first_joined_at TIMESTAMPTZ NOT NULL,
    last_joined_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT attendance_records_session_enrollment_key UNIQUE (session_id, enrollment_id),
    CONSTRAINT attendance_records_session_user_key UNIQUE (session_id, user_id),
    CONSTRAINT attendance_records_session_course_fk
        FOREIGN KEY (session_id, course_id)
        REFERENCES academy.class_sessions (id, course_id) ON DELETE RESTRICT,
    CONSTRAINT attendance_records_enrollment_course_user_fk
        FOREIGN KEY (enrollment_id, course_id, user_id)
        REFERENCES academy.enrollments (id, course_id, user_id) ON DELETE RESTRICT,
    CONSTRAINT attendance_records_timeline_check
        CHECK (
            first_joined_at <= last_joined_at
            AND created_at = first_joined_at
            AND updated_at = last_joined_at
        )
);

CREATE INDEX idx_attendance_records_enrollment_session
    ON academy.attendance_records (enrollment_id, session_id);

CREATE INDEX idx_attendance_records_course_user_joined
    ON academy.attendance_records (course_id, user_id, first_joined_at);

CREATE FUNCTION academy.enforce_attendance_join()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
        FROM academy.class_sessions AS session
        JOIN academy.enrollments AS enrollment
          ON enrollment.id = NEW.enrollment_id
         AND enrollment.course_id = NEW.course_id
         AND enrollment.user_id = NEW.user_id
        WHERE session.id = NEW.session_id
          AND session.course_id = NEW.course_id
          AND session.cancelled_at IS NULL
          AND enrollment.status = 'active'
          AND enrollment.activated_at IS NOT NULL
          AND enrollment.activated_at <= NEW.first_joined_at
          AND NEW.first_joined_at >= session.starts_at - INTERVAL '15 minutes'
          AND NEW.first_joined_at < session.ends_at
          AND NEW.last_joined_at < session.ends_at
    ) THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514',
            CONSTRAINT = 'attendance_records_join_scope_check',
            MESSAGE = 'attendance requires an active exact-course enrollment inside the session join window';
    END IF;
    RETURN NULL;
END;
$$;

CREATE CONSTRAINT TRIGGER attendance_records_join_scope_check
    AFTER INSERT OR UPDATE ON academy.attendance_records
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW
    EXECUTE FUNCTION academy.enforce_attendance_join();

CREATE FUNCTION academy.enforce_attendance_update()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    IF NEW.id <> OLD.id
       OR NEW.session_id <> OLD.session_id
       OR NEW.enrollment_id <> OLD.enrollment_id
       OR NEW.course_id <> OLD.course_id
       OR NEW.user_id <> OLD.user_id
       OR NEW.first_joined_at <> OLD.first_joined_at
       OR NEW.created_at <> OLD.created_at
       OR NEW.last_joined_at < OLD.last_joined_at
       OR NEW.updated_at < OLD.updated_at THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514',
            CONSTRAINT = 'attendance_records_update_check',
            MESSAGE = 'attendance identity and first join are immutable; latest join may only advance';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER attendance_records_update_check
    BEFORE UPDATE ON academy.attendance_records
    FOR EACH ROW
    EXECUTE FUNCTION academy.enforce_attendance_update();

CREATE FUNCTION academy.prevent_attendance_delete()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    RAISE EXCEPTION USING
        ERRCODE = '23514',
        CONSTRAINT = 'attendance_records_delete_check',
        MESSAGE = 'attendance evidence cannot be deleted';
END;
$$;

CREATE TRIGGER attendance_records_delete_check
    BEFORE DELETE ON academy.attendance_records
    FOR EACH ROW
    EXECUTE FUNCTION academy.prevent_attendance_delete();

CREATE FUNCTION academy.prevent_attended_session_reschedule()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    IF (NEW.starts_at, NEW.ends_at) <> (OLD.starts_at, OLD.ends_at)
       AND EXISTS (
           SELECT 1 FROM academy.attendance_records
           WHERE session_id = OLD.id
       ) THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514',
            CONSTRAINT = 'class_sessions_attendance_reschedule_check',
            MESSAGE = 'a class session cannot be rescheduled after attendance is recorded';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER class_sessions_attendance_reschedule_check
    BEFORE UPDATE OF starts_at, ends_at ON academy.class_sessions
    FOR EACH ROW
    EXECUTE FUNCTION academy.prevent_attended_session_reschedule();

COMMIT;
