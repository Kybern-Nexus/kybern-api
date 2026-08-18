BEGIN;

DROP TRIGGER IF EXISTS class_session_recordings_immutable_check ON academy.class_session_recordings;
DROP TRIGGER IF EXISTS class_session_reschedules_immutable_check ON academy.class_session_reschedules;
DROP FUNCTION IF EXISTS academy.prevent_class_session_history_mutation();

DROP TRIGGER IF EXISTS class_session_recordings_publication_check ON academy.class_session_recordings;
DROP FUNCTION IF EXISTS academy.enforce_session_recording_publication();

DROP TRIGGER IF EXISTS class_session_reschedules_state_check ON academy.class_session_reschedules;
DROP FUNCTION IF EXISTS academy.enforce_class_session_reschedule();

DROP TRIGGER IF EXISTS class_sessions_update_check ON academy.class_sessions;
DROP FUNCTION IF EXISTS academy.enforce_class_session_update();

DROP TRIGGER IF EXISTS class_sessions_course_scope_check ON academy.class_sessions;
DROP FUNCTION IF EXISTS academy.enforce_class_session_scope();

DROP TABLE IF EXISTS academy.class_session_recordings;
DROP TABLE IF EXISTS academy.class_session_reschedules;
DROP TABLE IF EXISTS academy.class_sessions;

ALTER TABLE academy.curriculum_weeks
    DROP CONSTRAINT IF EXISTS curriculum_weeks_id_version_key;

COMMIT;
