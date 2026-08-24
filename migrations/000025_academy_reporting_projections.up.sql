BEGIN;

INSERT INTO auth.permissions (id, permission_key, name, description, created_at, updated_at)
VALUES (
    '00000000-0000-4000-8000-000000000025'::uuid,
    'academy.reporting.read',
    'Read Academy reports',
    'Reads administrator-wide and assigned-course Academy operational projections.',
    TIMESTAMPTZ '2026-08-24 00:00:00+00',
    TIMESTAMPTZ '2026-08-24 00:00:00+00'
);

CREATE INDEX idx_capstones_course_status
    ON academy.capstones (course_id, status, submitted_at, id);
CREATE INDEX idx_graduations_course_approved
    ON academy.graduations (course_id, approved_at DESC, id);
CREATE INDEX idx_assignment_submissions_course_status
    ON academy.assignment_submissions (course_id, status, updated_at DESC, id);
CREATE INDEX idx_lab_submissions_course_status
    ON academy.lab_submissions (course_id, status, updated_at DESC, id);
CREATE INDEX idx_disciplinary_actions_course_status
    ON academy.disciplinary_actions (course_id, status, issued_at DESC, id);

CREATE VIEW academy.course_administration_reports_v1 AS
WITH application_stats AS (
    SELECT course_id,
           COUNT(*) AS applications,
           COUNT(*) FILTER (WHERE status = 'draft') AS draft_applications,
           COUNT(*) FILTER (WHERE status = 'payment_pending') AS payment_pending_applications,
           COUNT(*) FILTER (WHERE status = 'seat_confirmed') AS seat_confirmed_applications,
           COUNT(*) FILTER (WHERE status IN ('abandoned', 'expired', 'withdrawn')) AS inactive_applications
    FROM academy.applications
    GROUP BY course_id
), reservation_stats AS (
    SELECT course_id,
           COUNT(*) FILTER (WHERE status = 'held' AND expires_at > CURRENT_TIMESTAMP) AS held_seats
    FROM academy.seat_reservations
    GROUP BY course_id
), enrollment_stats AS (
    SELECT course_id,
           COUNT(*) AS enrollments,
           COUNT(*) FILTER (WHERE status = 'pending') AS pending_enrollments,
           COUNT(*) FILTER (WHERE status = 'active') AS active_enrollments,
           COUNT(*) FILTER (WHERE status = 'suspended') AS suspended_enrollments,
           COUNT(*) FILTER (WHERE status = 'completed') AS completed_enrollments,
           COUNT(*) FILTER (WHERE status = 'cancelled') AS cancelled_enrollments,
           COUNT(*) FILTER (WHERE status = 'disqualified') AS disqualified_enrollments,
           COUNT(*) FILTER (WHERE payment_lock_id IS NOT NULL) AS payment_locked_enrollments
    FROM academy.enrollments
    GROUP BY course_id
), curriculum_stats AS (
    SELECT course_id,
           COUNT(*) FILTER (WHERE status = 'in_review') AS curricula_in_review
    FROM academy.curriculum_versions
    GROUP BY course_id
), session_stats AS (
    SELECT course_id,
           COUNT(*) FILTER (WHERE cancelled_at IS NULL AND starts_at > CURRENT_TIMESTAMP) AS upcoming_sessions,
           COUNT(*) FILTER (WHERE cancelled_at IS NULL AND ends_at <= CURRENT_TIMESTAMP) AS completed_sessions,
           COUNT(*) FILTER (WHERE cancelled_at IS NOT NULL) AS cancelled_sessions
    FROM academy.class_sessions
    GROUP BY course_id
), attendance_stats AS (
    SELECT course_id, COUNT(*) AS attendance_records
    FROM academy.attendance_records
    GROUP BY course_id
), assignment_stats AS (
    SELECT course_id, COUNT(*) AS assignments
    FROM academy.assignments
    GROUP BY course_id
), assignment_submission_stats AS (
    SELECT course_id,
           COUNT(*) AS assignment_submissions,
           COUNT(*) FILTER (WHERE status = 'pending') AS assignment_submissions_awaiting_grade
    FROM academy.assignment_submissions
    GROUP BY course_id
), lab_stats AS (
    SELECT course_id, COUNT(*) AS labs
    FROM academy.break_it_labs
    GROUP BY course_id
), lab_submission_stats AS (
    SELECT course_id,
           COUNT(*) AS lab_submissions,
           COUNT(*) FILTER (WHERE status = 'pending') AS lab_submissions_awaiting_review
    FROM academy.lab_submissions
    GROUP BY course_id
), discussion_stats AS (
    SELECT course_id,
           COUNT(*) FILTER (WHERE status = 'open') AS open_discussions
    FROM academy.discussion_threads
    GROUP BY course_id
), capstone_stats AS (
    SELECT course_id,
           COUNT(*) FILTER (WHERE status = 'submitted') AS capstones_awaiting_review,
           COUNT(*) FILTER (WHERE status = 'changes_requested') AS capstones_changes_requested
    FROM academy.capstones
    GROUP BY course_id
), graduation_stats AS (
    SELECT course_id, COUNT(*) AS graduations
    FROM academy.graduations
    GROUP BY course_id
)
SELECT cohort.id AS cohort_id,
       cohort.code AS cohort_code,
       cohort.name AS cohort_name,
       cohort.status AS cohort_status,
       course.id AS course_id,
       course.code AS course_code,
       course.name AS course_name,
       course.status AS course_status,
       lead.instructor_user_id AS lead_instructor_user_id,
       COALESCE(application_stats.applications, 0) AS applications,
       COALESCE(application_stats.draft_applications, 0) AS draft_applications,
       COALESCE(application_stats.payment_pending_applications, 0) AS payment_pending_applications,
       COALESCE(application_stats.seat_confirmed_applications, 0) AS seat_confirmed_applications,
       COALESCE(application_stats.inactive_applications, 0) AS inactive_applications,
       COALESCE(reservation_stats.held_seats, 0) AS held_seats,
       COALESCE(enrollment_stats.enrollments, 0) AS enrollments,
       COALESCE(enrollment_stats.pending_enrollments, 0) AS pending_enrollments,
       COALESCE(enrollment_stats.active_enrollments, 0) AS active_enrollments,
       COALESCE(enrollment_stats.suspended_enrollments, 0) AS suspended_enrollments,
       COALESCE(enrollment_stats.completed_enrollments, 0) AS completed_enrollments,
       COALESCE(enrollment_stats.cancelled_enrollments, 0) AS cancelled_enrollments,
       COALESCE(enrollment_stats.disqualified_enrollments, 0) AS disqualified_enrollments,
       COALESCE(enrollment_stats.payment_locked_enrollments, 0) AS payment_locked_enrollments,
       COALESCE(curriculum_stats.curricula_in_review, 0) AS curricula_in_review,
       COALESCE(session_stats.upcoming_sessions, 0) AS upcoming_sessions,
       COALESCE(session_stats.completed_sessions, 0) AS completed_sessions,
       COALESCE(session_stats.cancelled_sessions, 0) AS cancelled_sessions,
       COALESCE(attendance_stats.attendance_records, 0) AS attendance_records,
       COALESCE(assignment_stats.assignments, 0) AS assignments,
       COALESCE(assignment_submission_stats.assignment_submissions, 0) AS assignment_submissions,
       COALESCE(assignment_submission_stats.assignment_submissions_awaiting_grade, 0) AS assignment_submissions_awaiting_grade,
       COALESCE(lab_stats.labs, 0) AS labs,
       COALESCE(lab_submission_stats.lab_submissions, 0) AS lab_submissions,
       COALESCE(lab_submission_stats.lab_submissions_awaiting_review, 0) AS lab_submissions_awaiting_review,
       COALESCE(discussion_stats.open_discussions, 0) AS open_discussions,
       COALESCE(capstone_stats.capstones_awaiting_review, 0) AS capstones_awaiting_review,
       COALESCE(capstone_stats.capstones_changes_requested, 0) AS capstones_changes_requested,
       COALESCE(graduation_stats.graduations, 0) AS graduations
FROM academy.courses AS course
JOIN academy.cohorts AS cohort ON cohort.id = course.cohort_id
JOIN academy.course_instructor_assignments AS lead
  ON lead.id = course.lead_instructor_assignment_id AND lead.course_id = course.id
LEFT JOIN application_stats ON application_stats.course_id = course.id
LEFT JOIN reservation_stats ON reservation_stats.course_id = course.id
LEFT JOIN enrollment_stats ON enrollment_stats.course_id = course.id
LEFT JOIN curriculum_stats ON curriculum_stats.course_id = course.id
LEFT JOIN session_stats ON session_stats.course_id = course.id
LEFT JOIN attendance_stats ON attendance_stats.course_id = course.id
LEFT JOIN assignment_stats ON assignment_stats.course_id = course.id
LEFT JOIN assignment_submission_stats ON assignment_submission_stats.course_id = course.id
LEFT JOIN lab_stats ON lab_stats.course_id = course.id
LEFT JOIN lab_submission_stats ON lab_submission_stats.course_id = course.id
LEFT JOIN discussion_stats ON discussion_stats.course_id = course.id
LEFT JOIN capstone_stats ON capstone_stats.course_id = course.id
LEFT JOIN graduation_stats ON graduation_stats.course_id = course.id;

CREATE VIEW academy.enrollment_administration_reports_v1 AS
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
       BTRIM(profile.first_name || ' ' || profile.last_name) AS display_name,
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
JOIN academy.application_profiles AS profile ON profile.application_id = enrollment.application_id
LEFT JOIN session_stats ON session_stats.enrollment_id = enrollment.id
LEFT JOIN assignment_stats ON assignment_stats.enrollment_id = enrollment.id
LEFT JOIN lab_stats ON lab_stats.enrollment_id = enrollment.id
LEFT JOIN thread_stats ON thread_stats.course_id = enrollment.course_id AND thread_stats.user_id = enrollment.user_id
LEFT JOIN reply_stats ON reply_stats.course_id = enrollment.course_id AND reply_stats.user_id = enrollment.user_id
LEFT JOIN discipline_stats ON discipline_stats.enrollment_id = enrollment.id
LEFT JOIN academy.capstones AS capstone ON capstone.enrollment_id = enrollment.id
LEFT JOIN academy.graduations AS graduation ON graduation.enrollment_id = enrollment.id;

COMMIT;
