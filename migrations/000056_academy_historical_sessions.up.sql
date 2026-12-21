BEGIN;

INSERT INTO auth.permissions(permission_key,name,description)
VALUES('academy.legacy_learning.apply','Import reviewed historical learning',
       'Import reviewed V1 learning evidence without live notifications or access grants.');

CREATE TABLE academy.legacy_session_receipts (
    session_id UUID PRIMARY KEY REFERENCES academy.class_sessions(id) ON DELETE RESTRICT,
    source_id TEXT NOT NULL UNIQUE CHECK (source_id ~ '^[1-9][0-9]*$'),
    initial_digest BYTEA NOT NULL CHECK (octet_length(initial_digest)=32),
    cutover_at TIMESTAMPTZ NOT NULL,
    imported_by_user_id UUID NOT NULL,
    course_id UUID NOT NULL,
    curriculum_version_id UUID NOT NULL,
    curriculum_week_id UUID NOT NULL,
    title TEXT NOT NULL,
    meeting_url TEXT NOT NULL,
    starts_at TIMESTAMPTZ NOT NULL,
    ends_at TIMESTAMPTZ NOT NULL,
    created_by_user_id UUID NOT NULL,
    source_created_at TIMESTAMPTZ NOT NULL,
    imported_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    CHECK (source_created_at<=starts_at AND starts_at<ends_at AND ends_at<=cutover_at AND cutover_at<=imported_at)
);

CREATE TABLE academy.legacy_attendance_receipts (
    attendance_id UUID PRIMARY KEY REFERENCES academy.attendance_records(id) ON DELETE RESTRICT,
    source_id TEXT NOT NULL UNIQUE CHECK (source_id ~ '^[1-9][0-9]*$'),
    initial_digest BYTEA NOT NULL CHECK (octet_length(initial_digest)=32),
    cutover_at TIMESTAMPTZ NOT NULL,
    imported_by_user_id UUID NOT NULL,
    session_id UUID NOT NULL REFERENCES academy.legacy_session_receipts(session_id),
    enrollment_id UUID NOT NULL,
    course_id UUID NOT NULL,
    user_id UUID NOT NULL,
    joined_at TIMESTAMPTZ NOT NULL,
    imported_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    CHECK (joined_at<=cutover_at AND cutover_at<=imported_at)
);

CREATE FUNCTION academy.enforce_legacy_learning_receipt() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF TG_TABLE_NAME='legacy_session_receipts' THEN
        IF NOT EXISTS (
            SELECT 1 FROM academy.class_sessions s JOIN academy.legacy_session_receipts r ON r.session_id=s.id
            WHERE s.id=NEW.session_id AND s.xmin=r.xmin
              AND (s.course_id,s.curriculum_version_id,s.curriculum_week_id,s.title,s.meeting_url,
                   s.starts_at,s.ends_at,s.created_by_user_id,s.created_at)
                = (NEW.course_id,NEW.curriculum_version_id,NEW.curriculum_week_id,NEW.title,NEW.meeting_url,
                   NEW.starts_at,NEW.ends_at,NEW.created_by_user_id,NEW.source_created_at)
              AND s.cancelled_at IS NULL
        ) THEN RAISE EXCEPTION 'historical session receipt must bind a new exact session' USING ERRCODE='23514'; END IF;
    ELSE
        IF NOT EXISTS (
            SELECT 1 FROM academy.attendance_records a JOIN academy.legacy_attendance_receipts r ON r.attendance_id=a.id
            WHERE a.id=NEW.attendance_id AND a.xmin=r.xmin
              AND (a.session_id,a.enrollment_id,a.course_id,a.user_id,a.first_joined_at,a.last_joined_at,a.created_at,a.updated_at)
                = (NEW.session_id,NEW.enrollment_id,NEW.course_id,NEW.user_id,NEW.joined_at,NEW.joined_at,NEW.joined_at,NEW.joined_at)
        ) THEN RAISE EXCEPTION 'historical attendance receipt must bind new exact join evidence' USING ERRCODE='23514'; END IF;
    END IF;
    RETURN NULL;
END;
$$;

CREATE CONSTRAINT TRIGGER legacy_session_receipt_binding AFTER INSERT ON academy.legacy_session_receipts
DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION academy.enforce_legacy_learning_receipt();
CREATE CONSTRAINT TRIGGER legacy_attendance_receipt_binding AFTER INSERT ON academy.legacy_attendance_receipts
DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION academy.enforce_legacy_learning_receipt();
CREATE TRIGGER legacy_session_receipt_immutable BEFORE UPDATE OR DELETE ON academy.legacy_session_receipts
FOR EACH ROW EXECUTE FUNCTION academy.prevent_class_session_history_mutation();
CREATE TRIGGER legacy_attendance_receipt_immutable BEFORE UPDATE OR DELETE ON academy.legacy_attendance_receipts
FOR EACH ROW EXECUTE FUNCTION academy.prevent_class_session_history_mutation();

ALTER TABLE academy.class_sessions DROP CONSTRAINT class_sessions_meeting_url_check;
ALTER TABLE academy.class_sessions ADD CONSTRAINT class_sessions_meeting_url_check
CHECK (meeting_url='' OR (CHAR_LENGTH(meeting_url) BETWEEN 9 AND 2048 AND meeting_url ~ '^https://[^[:space:]]+$'));

CREATE OR REPLACE FUNCTION academy.enforce_class_session_scope() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS(SELECT 1 FROM academy.legacy_session_receipts WHERE session_id=NEW.id) THEN
        IF NOT EXISTS (
            SELECT 1 FROM academy.class_sessions s
            JOIN academy.legacy_session_receipts r ON r.session_id=s.id
            JOIN academy.courses c ON c.id=s.course_id
            JOIN academy.cohorts h ON h.id=c.cohort_id
            JOIN academy.curriculum_versions v ON v.id=s.curriculum_version_id AND v.course_id=c.id
            WHERE s.id=NEW.id AND v.status='approved'
              AND (r.course_id,r.curriculum_version_id,r.curriculum_week_id,r.title,r.meeting_url,r.created_by_user_id,r.source_created_at)
                = (s.course_id,s.curriculum_version_id,s.curriculum_week_id,s.title,s.meeting_url,s.created_by_user_id,s.created_at)
              AND s.starts_at=r.starts_at AND s.ends_at=r.ends_at
              AND s.starts_at>=h.starts_at AND s.ends_at<=h.ends_at
        ) THEN RAISE EXCEPTION 'historical session scope differs from receipt' USING ERRCODE='23514'; END IF;
    ELSIF EXISTS (
        SELECT 1 FROM academy.class_sessions s JOIN academy.courses c ON c.id=s.course_id
        JOIN academy.cohorts h ON h.id=c.cohort_id WHERE s.id=NEW.id
          AND (c.status<>'published' OR h.status IN('completed','cancelled')
               OR c.published_curriculum_version_id<>s.curriculum_version_id
               OR s.starts_at<h.starts_at OR s.ends_at>h.ends_at OR s.meeting_url='')
    ) THEN
        RAISE EXCEPTION 'live sessions require published current curriculum, valid meeting link and cohort window'
            USING ERRCODE='23514',CONSTRAINT='class_sessions_course_scope_check';
    END IF;
    RETURN NULL;
END;
$$;

CREATE OR REPLACE FUNCTION academy.enforce_attendance_join() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM academy.class_sessions s JOIN academy.enrollments e
          ON e.id=NEW.enrollment_id AND e.course_id=NEW.course_id AND e.user_id=NEW.user_id
        WHERE s.id=NEW.session_id AND s.course_id=NEW.course_id AND s.cancelled_at IS NULL
          AND e.activated_at IS NOT NULL AND e.activated_at<=NEW.first_joined_at
          AND NEW.first_joined_at>=s.starts_at-INTERVAL '15 minutes'
          AND NEW.first_joined_at<s.ends_at AND NEW.last_joined_at<s.ends_at
          AND (e.status='active' OR EXISTS (
              SELECT 1 FROM academy.legacy_attendance_receipts r
              WHERE r.attendance_id=NEW.id AND r.session_id=NEW.session_id
                AND r.enrollment_id=NEW.enrollment_id AND r.course_id=NEW.course_id AND r.user_id=NEW.user_id
                AND r.joined_at=NEW.first_joined_at
                AND (e.completed_at IS NULL OR NEW.last_joined_at<=e.completed_at)
                AND (e.disqualified_at IS NULL OR NEW.last_joined_at<e.disqualified_at)
                AND (e.cancelled_at IS NULL OR NEW.last_joined_at<e.cancelled_at)
          ))
    ) THEN RAISE EXCEPTION 'attendance requires live eligibility or exact historical receipt within the join window'
        USING ERRCODE='23514',CONSTRAINT='attendance_records_join_scope_check'; END IF;
    RETURN NULL;
END;
$$;
COMMIT;
