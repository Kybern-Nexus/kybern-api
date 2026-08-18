BEGIN;

DROP TRIGGER IF EXISTS class_sessions_attendance_reschedule_check ON academy.class_sessions;
DROP FUNCTION IF EXISTS academy.prevent_attended_session_reschedule();

DROP TRIGGER IF EXISTS attendance_records_delete_check ON academy.attendance_records;
DROP FUNCTION IF EXISTS academy.prevent_attendance_delete();

DROP TRIGGER IF EXISTS attendance_records_update_check ON academy.attendance_records;
DROP FUNCTION IF EXISTS academy.enforce_attendance_update();

DROP TRIGGER IF EXISTS attendance_records_join_scope_check ON academy.attendance_records;
DROP FUNCTION IF EXISTS academy.enforce_attendance_join();

DROP TABLE IF EXISTS academy.attendance_records;

ALTER TABLE academy.enrollments
    DROP CONSTRAINT IF EXISTS enrollments_id_course_user_key;

COMMIT;
