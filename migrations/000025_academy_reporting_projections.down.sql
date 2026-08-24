BEGIN;

DROP VIEW IF EXISTS academy.enrollment_administration_reports_v1;
DROP VIEW IF EXISTS academy.course_administration_reports_v1;

DROP INDEX IF EXISTS academy.idx_disciplinary_actions_course_status;
DROP INDEX IF EXISTS academy.idx_lab_submissions_course_status;
DROP INDEX IF EXISTS academy.idx_assignment_submissions_course_status;
DROP INDEX IF EXISTS academy.idx_graduations_course_approved;
DROP INDEX IF EXISTS academy.idx_capstones_course_status;

DELETE FROM auth.permissions WHERE permission_key = 'academy.reporting.read';

COMMIT;
