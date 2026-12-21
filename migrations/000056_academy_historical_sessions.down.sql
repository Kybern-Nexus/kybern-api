BEGIN;
LOCK TABLE academy.legacy_session_receipts,academy.legacy_attendance_receipts IN ACCESS EXCLUSIVE MODE;
DO $$ BEGIN
    IF EXISTS(SELECT 1 FROM academy.legacy_session_receipts) OR EXISTS(SELECT 1 FROM academy.legacy_attendance_receipts) THEN
        RAISE EXCEPTION 'cannot remove historical learning provenance while imported evidence exists';
    END IF;
END $$;

CREATE OR REPLACE FUNCTION academy.enforce_class_session_scope() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM academy.class_sessions s JOIN academy.courses c ON c.id=s.course_id
        JOIN academy.cohorts h ON h.id=c.cohort_id WHERE s.id=NEW.id
          AND (c.status<>'published' OR h.status IN('completed','cancelled')
               OR c.published_curriculum_version_id<>s.curriculum_version_id
               OR s.starts_at<h.starts_at OR s.ends_at>h.ends_at)
    ) THEN RAISE EXCEPTION 'class sessions require published curriculum and cohort schedule'
        USING ERRCODE='23514',CONSTRAINT='class_sessions_course_scope_check'; END IF;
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
          AND e.status='active' AND e.activated_at IS NOT NULL AND e.activated_at<=NEW.first_joined_at
          AND NEW.first_joined_at>=s.starts_at-INTERVAL '15 minutes'
          AND NEW.first_joined_at<s.ends_at AND NEW.last_joined_at<s.ends_at
    ) THEN RAISE EXCEPTION 'attendance requires active enrollment inside session window'
        USING ERRCODE='23514',CONSTRAINT='attendance_records_join_scope_check'; END IF;
    RETURN NULL;
END;
$$;

ALTER TABLE academy.class_sessions DROP CONSTRAINT class_sessions_meeting_url_check;
ALTER TABLE academy.class_sessions ADD CONSTRAINT class_sessions_meeting_url_check
CHECK (CHAR_LENGTH(meeting_url) BETWEEN 9 AND 2048 AND meeting_url ~ '^https://[^[:space:]]+$');
DROP TABLE academy.legacy_attendance_receipts;
DROP TABLE academy.legacy_session_receipts;
DROP FUNCTION academy.enforce_legacy_learning_receipt();
DELETE FROM auth.role_permissions rp USING auth.permissions p
WHERE rp.permission_id=p.id AND p.permission_key='academy.legacy_learning.apply';
DELETE FROM auth.permissions WHERE permission_key='academy.legacy_learning.apply';
COMMIT;
