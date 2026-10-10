-- Preserve real enrollment evidence when an admissions profile is absent or retained separately.
BEGIN;
CREATE OR REPLACE VIEW academy.enrollment_administration_reports_v1 AS
WITH session_stats AS (
    SELECT enrollment.id AS enrollment_id,
           COUNT(session.id) FILTER (
               WHERE session.cancelled_at IS NULL
                 AND enrollment.activated_at IS NOT NULL
                 AND session.starts_at >= enrollment.activated_at
                 AND session.starts_at <= CURRENT_TIMESTAMP
           ) AS sessions_started_since_activation,
           COUNT(attendance.id) AS attendance_records
    FROM academy.enrollments AS enrollment
    LEFT JOIN academy.class_sessions AS session ON session.course_id = enrollment.course_id
    LEFT JOIN academy.attendance_records AS attendance
      ON attendance.session_id = session.id AND attendance.enrollment_id = enrollment.id
    GROUP BY enrollment.id
), assignment_stats AS (
    SELECT enrollment.id AS enrollment_id,
           COUNT(assignment.id) FILTER (
               WHERE enrollment.activated_at IS NOT NULL AND assignment.due_at >= enrollment.activated_at
           ) AS assignments_available_since_activation,
           COUNT(submission.id) AS assignment_submissions,
           COUNT(submission.id) FILTER (WHERE submission.status IN ('passed', 'failed')) AS graded_assignment_submissions,
           COUNT(submission.id) FILTER (WHERE submission.status = 'passed') AS passed_assignment_submissions
    FROM academy.enrollments AS enrollment
    LEFT JOIN academy.assignments AS assignment ON assignment.course_id = enrollment.course_id
    LEFT JOIN academy.assignment_submissions AS submission
      ON submission.assignment_id = assignment.id AND submission.enrollment_id = enrollment.id
    GROUP BY enrollment.id
), lab_stats AS (
    SELECT enrollment.id AS enrollment_id,
           COUNT(lab.id) FILTER (
               WHERE enrollment.activated_at IS NOT NULL AND lab.status <> 'draft' AND lab.closes_at >= enrollment.activated_at
           ) AS labs_available_since_activation,
           COUNT(submission.id) AS lab_submissions,
           COUNT(submission.id) FILTER (WHERE submission.status = 'accepted') AS accepted_lab_submissions
    FROM academy.enrollments AS enrollment
    LEFT JOIN academy.break_it_labs AS lab ON lab.course_id = enrollment.course_id
    LEFT JOIN academy.lab_submissions AS submission
      ON submission.lab_id = lab.id AND submission.enrollment_id = enrollment.id
    GROUP BY enrollment.id
), thread_stats AS (
    SELECT course_id, author_user_id AS user_id, COUNT(*) AS discussion_threads
    FROM academy.discussion_threads
    WHERE status <> 'removed'
    GROUP BY course_id, author_user_id
), reply_stats AS (
    SELECT course_id, author_user_id AS user_id, COUNT(*) AS discussion_replies
    FROM academy.discussion_replies
    WHERE status <> 'removed'
    GROUP BY course_id, author_user_id
), discipline_stats AS (
    SELECT enrollment_id,
           COUNT(*) FILTER (WHERE status = 'active') AS active_disciplinary_actions
    FROM academy.disciplinary_actions
    GROUP BY enrollment_id
)
SELECT enrollment.id AS enrollment_id,
       enrollment.application_id,
       enrollment.cohort_id,
       enrollment.course_id,
       enrollment.user_id,
       COALESCE(NULLIF(BTRIM(profile.first_name || ' ' || profile.last_name), ''), enrollment.user_id::text) AS display_name,
       enrollment.status AS enrollment_status,
       enrollment.payment_lock_id IS NOT NULL AS payment_locked,
       enrollment.activated_at,
       enrollment.completed_at,
       enrollment.created_at,
       enrollment.updated_at,
       COALESCE(session_stats.sessions_started_since_activation, 0) AS sessions_started_since_activation,
       COALESCE(session_stats.attendance_records, 0) AS attendance_records,
       COALESCE(assignment_stats.assignments_available_since_activation, 0) AS assignments_available_since_activation,
       COALESCE(assignment_stats.assignment_submissions, 0) AS assignment_submissions,
       COALESCE(assignment_stats.graded_assignment_submissions, 0) AS graded_assignment_submissions,
       COALESCE(assignment_stats.passed_assignment_submissions, 0) AS passed_assignment_submissions,
       COALESCE(lab_stats.labs_available_since_activation, 0) AS labs_available_since_activation,
       COALESCE(lab_stats.lab_submissions, 0) AS lab_submissions,
       COALESCE(lab_stats.accepted_lab_submissions, 0) AS accepted_lab_submissions,
       COALESCE(thread_stats.discussion_threads, 0) AS discussion_threads,
       COALESCE(reply_stats.discussion_replies, 0) AS discussion_replies,
       COALESCE(discipline_stats.active_disciplinary_actions, 0) AS active_disciplinary_actions,
       capstone.status AS capstone_status,
       graduation.id IS NOT NULL AS graduated
FROM academy.enrollments AS enrollment
LEFT JOIN academy.application_profiles AS profile ON profile.application_id = enrollment.application_id
LEFT JOIN session_stats ON session_stats.enrollment_id = enrollment.id
LEFT JOIN assignment_stats ON assignment_stats.enrollment_id = enrollment.id
LEFT JOIN lab_stats ON lab_stats.enrollment_id = enrollment.id
LEFT JOIN thread_stats ON thread_stats.course_id = enrollment.course_id AND thread_stats.user_id = enrollment.user_id
LEFT JOIN reply_stats ON reply_stats.course_id = enrollment.course_id AND reply_stats.user_id = enrollment.user_id
LEFT JOIN discipline_stats ON discipline_stats.enrollment_id = enrollment.id
LEFT JOIN academy.capstones AS capstone ON capstone.enrollment_id = enrollment.id
LEFT JOIN academy.graduations AS graduation ON graduation.enrollment_id = enrollment.id;
COMMIT;
