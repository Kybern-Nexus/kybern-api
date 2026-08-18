BEGIN;

ALTER TABLE academy.curriculum_weeks
    ADD CONSTRAINT curriculum_weeks_id_version_key
    UNIQUE (id, curriculum_version_id);

CREATE TABLE academy.class_sessions (
    id UUID PRIMARY KEY,
    course_id UUID NOT NULL,
    curriculum_version_id UUID NOT NULL,
    curriculum_week_id UUID NOT NULL,
    title TEXT NOT NULL,
    meeting_url TEXT NOT NULL,
    starts_at TIMESTAMPTZ NOT NULL,
    ends_at TIMESTAMPTZ NOT NULL,
    created_by_user_id UUID NOT NULL,
    cancelled_at TIMESTAMPTZ,
    cancellation_reason TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT class_sessions_id_course_key UNIQUE (id, course_id),
    CONSTRAINT class_sessions_course_fk
        FOREIGN KEY (course_id) REFERENCES academy.courses (id) ON DELETE RESTRICT,
    CONSTRAINT class_sessions_version_course_fk
        FOREIGN KEY (curriculum_version_id, course_id)
        REFERENCES academy.curriculum_versions (id, course_id) ON DELETE RESTRICT,
    CONSTRAINT class_sessions_week_version_fk
        FOREIGN KEY (curriculum_week_id, curriculum_version_id)
        REFERENCES academy.curriculum_weeks (id, curriculum_version_id) ON DELETE RESTRICT,
    CONSTRAINT class_sessions_title_check
        CHECK (title = BTRIM(title) AND CHAR_LENGTH(title) BETWEEN 1 AND 200),
    CONSTRAINT class_sessions_meeting_url_check
        CHECK (CHAR_LENGTH(meeting_url) BETWEEN 9 AND 2048 AND meeting_url ~ '^https://[^[:space:]]+$'),
    CONSTRAINT class_sessions_window_check
        CHECK (ends_at >= starts_at + INTERVAL '15 minutes' AND ends_at <= starts_at + INTERVAL '12 hours'),
    CONSTRAINT class_sessions_timeline_check
        CHECK (
            updated_at >= created_at
            AND (
                (cancelled_at IS NULL AND cancellation_reason = '')
                OR (
                    cancelled_at BETWEEN created_at AND updated_at
                    AND cancelled_at < ends_at
                    AND cancellation_reason = BTRIM(cancellation_reason)
                    AND CHAR_LENGTH(cancellation_reason) BETWEEN 1 AND 500
                )
            )
        )
);

CREATE INDEX idx_class_sessions_course_schedule
    ON academy.class_sessions (course_id, starts_at, id);

CREATE INDEX idx_class_sessions_week_schedule
    ON academy.class_sessions (curriculum_week_id, starts_at, id);

CREATE TABLE academy.class_session_reschedules (
    id UUID PRIMARY KEY,
    session_id UUID NOT NULL,
    actor_user_id UUID NOT NULL,
    previous_starts_at TIMESTAMPTZ NOT NULL,
    previous_ends_at TIMESTAMPTZ NOT NULL,
    new_starts_at TIMESTAMPTZ NOT NULL,
    new_ends_at TIMESTAMPTZ NOT NULL,
    reason TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT class_session_reschedules_session_fk
        FOREIGN KEY (session_id) REFERENCES academy.class_sessions (id) ON DELETE RESTRICT,
    CONSTRAINT class_session_reschedules_windows_check
        CHECK (
            previous_ends_at >= previous_starts_at + INTERVAL '15 minutes'
            AND previous_ends_at <= previous_starts_at + INTERVAL '12 hours'
            AND new_ends_at >= new_starts_at + INTERVAL '15 minutes'
            AND new_ends_at <= new_starts_at + INTERVAL '12 hours'
            AND (previous_starts_at, previous_ends_at) <> (new_starts_at, new_ends_at)
        ),
    CONSTRAINT class_session_reschedules_reason_check
        CHECK (reason = BTRIM(reason) AND CHAR_LENGTH(reason) BETWEEN 1 AND 500)
);

CREATE INDEX idx_class_session_reschedules_session_created
    ON academy.class_session_reschedules (session_id, created_at, id);

CREATE TABLE academy.class_session_recordings (
    id UUID PRIMARY KEY,
    session_id UUID NOT NULL,
    position INTEGER NOT NULL,
    title TEXT NOT NULL,
    url TEXT NOT NULL,
    published_by_user_id UUID NOT NULL,
    published_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT class_session_recordings_session_position_key UNIQUE (session_id, position),
    CONSTRAINT class_session_recordings_session_url_key UNIQUE (session_id, url),
    CONSTRAINT class_session_recordings_session_fk
        FOREIGN KEY (session_id) REFERENCES academy.class_sessions (id) ON DELETE RESTRICT,
    CONSTRAINT class_session_recordings_position_check CHECK (position BETWEEN 1 AND 20),
    CONSTRAINT class_session_recordings_title_check
        CHECK (title = BTRIM(title) AND CHAR_LENGTH(title) BETWEEN 1 AND 200),
    CONSTRAINT class_session_recordings_url_check
        CHECK (CHAR_LENGTH(url) BETWEEN 9 AND 2048 AND url ~ '^https://[^[:space:]]+$')
);

CREATE FUNCTION academy.enforce_class_session_scope()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    IF EXISTS (
        SELECT 1
        FROM academy.class_sessions AS session
        JOIN academy.courses AS course ON course.id = session.course_id
        JOIN academy.cohorts AS cohort ON cohort.id = course.cohort_id
        WHERE session.id = NEW.id
          AND (
              course.status <> 'published'
              OR cohort.status IN ('completed', 'cancelled')
              OR course.published_curriculum_version_id <> session.curriculum_version_id
              OR session.starts_at < cohort.starts_at
              OR session.ends_at > cohort.ends_at
          )
    ) THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514',
            CONSTRAINT = 'class_sessions_course_scope_check',
            MESSAGE = 'class sessions require the course published curriculum and must fit within the cohort schedule';
    END IF;
    RETURN NULL;
END;
$$;

CREATE CONSTRAINT TRIGGER class_sessions_course_scope_check
    AFTER INSERT OR UPDATE ON academy.class_sessions
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW
    EXECUTE FUNCTION academy.enforce_class_session_scope();

CREATE FUNCTION academy.enforce_class_session_update()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    IF NEW.id <> OLD.id
       OR NEW.course_id <> OLD.course_id
       OR NEW.curriculum_version_id <> OLD.curriculum_version_id
       OR NEW.curriculum_week_id <> OLD.curriculum_week_id
       OR NEW.title <> OLD.title
       OR NEW.meeting_url <> OLD.meeting_url
       OR NEW.created_by_user_id <> OLD.created_by_user_id
       OR NEW.created_at <> OLD.created_at
       OR NEW.updated_at <= OLD.updated_at THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514', CONSTRAINT = 'class_sessions_update_check',
            MESSAGE = 'class session identity is immutable and update time must advance';
    END IF;

    IF (NEW.starts_at, NEW.ends_at) <> (OLD.starts_at, OLD.ends_at) THEN
        IF OLD.cancelled_at IS NOT NULL OR NEW.cancelled_at IS NOT NULL OR NOT EXISTS (
            SELECT 1 FROM academy.class_session_reschedules AS change
            WHERE change.session_id = OLD.id
              AND change.previous_starts_at = OLD.starts_at
              AND change.previous_ends_at = OLD.ends_at
              AND change.new_starts_at = NEW.starts_at
              AND change.new_ends_at = NEW.ends_at
              AND change.created_at = NEW.updated_at
        ) THEN
            RAISE EXCEPTION USING
                ERRCODE = '23514', CONSTRAINT = 'class_sessions_reschedule_history_check',
                MESSAGE = 'class session schedule changes require matching immutable history';
        END IF;
    ELSIF OLD.cancelled_at IS NULL AND NEW.cancelled_at IS NOT NULL THEN
        NULL;
    ELSIF OLD.cancelled_at IS DISTINCT FROM NEW.cancelled_at
       OR OLD.cancellation_reason <> NEW.cancellation_reason THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514', CONSTRAINT = 'class_sessions_cancellation_immutable_check',
            MESSAGE = 'class session cancellation is terminal';
    ELSIF NOT EXISTS (
        SELECT 1 FROM academy.class_session_recordings AS recording
        WHERE recording.session_id = OLD.id
          AND recording.published_at = NEW.updated_at
    ) THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514', CONSTRAINT = 'class_sessions_update_reason_check',
            MESSAGE = 'class session updates require a reschedule, cancellation, or recording';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER class_sessions_update_check
    BEFORE UPDATE ON academy.class_sessions
    FOR EACH ROW EXECUTE FUNCTION academy.enforce_class_session_update();

CREATE FUNCTION academy.enforce_class_session_reschedule()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM academy.class_sessions AS session
        WHERE session.id = NEW.session_id
          AND session.starts_at = NEW.new_starts_at
          AND session.ends_at = NEW.new_ends_at
          AND session.updated_at = NEW.created_at
          AND NEW.created_at < NEW.previous_starts_at
    ) THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514', CONSTRAINT = 'class_session_reschedules_state_check',
            MESSAGE = 'reschedule history must match the atomically updated future session';
    END IF;
    RETURN NULL;
END;
$$;

CREATE CONSTRAINT TRIGGER class_session_reschedules_state_check
    AFTER INSERT ON academy.class_session_reschedules
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION academy.enforce_class_session_reschedule();

CREATE FUNCTION academy.enforce_session_recording_publication()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
DECLARE
    expected_position INTEGER;
BEGIN
    SELECT COALESCE(MAX(position), 0) + 1 INTO expected_position
    FROM academy.class_session_recordings
    WHERE session_id = NEW.session_id AND id <> NEW.id;

    IF NEW.position <> expected_position OR NOT EXISTS (
        SELECT 1 FROM academy.class_sessions AS session
        WHERE session.id = NEW.session_id
          AND session.cancelled_at IS NULL
          AND NEW.published_at >= session.starts_at
    ) THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514', CONSTRAINT = 'class_session_recordings_publication_check',
            MESSAGE = 'recordings must append contiguously after a non-cancelled session starts';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER class_session_recordings_publication_check
    BEFORE INSERT ON academy.class_session_recordings
    FOR EACH ROW EXECUTE FUNCTION academy.enforce_session_recording_publication();

CREATE FUNCTION academy.prevent_class_session_history_mutation()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    RAISE EXCEPTION USING
        ERRCODE = '23514',
        CONSTRAINT = 'class_session_history_immutable_check',
        MESSAGE = 'class session history is immutable';
END;
$$;

CREATE TRIGGER class_session_reschedules_immutable_check
    BEFORE UPDATE OR DELETE ON academy.class_session_reschedules
    FOR EACH ROW EXECUTE FUNCTION academy.prevent_class_session_history_mutation();

CREATE TRIGGER class_session_recordings_immutable_check
    BEFORE UPDATE OR DELETE ON academy.class_session_recordings
    FOR EACH ROW EXECUTE FUNCTION academy.prevent_class_session_history_mutation();

COMMIT;
