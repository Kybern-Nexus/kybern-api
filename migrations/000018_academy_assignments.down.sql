BEGIN;

DROP TRIGGER IF EXISTS assignment_grades_immutable_check ON academy.assignment_grades;
DROP TRIGGER IF EXISTS assignment_submission_files_immutable_check ON academy.assignment_submission_files;
DROP TRIGGER IF EXISTS assignment_submission_revisions_immutable_check ON academy.assignment_submission_revisions;
DROP TRIGGER IF EXISTS assignment_submissions_delete_check ON academy.assignment_submissions;
DROP TRIGGER IF EXISTS assignments_delete_check ON academy.assignments;
DROP FUNCTION IF EXISTS academy.prevent_assignment_history_mutation();

DROP TRIGGER IF EXISTS assignment_grades_score_outcome_check ON academy.assignment_grades;
DROP FUNCTION IF EXISTS academy.enforce_assignment_grade();

DROP TRIGGER IF EXISTS assignment_submissions_update_check ON academy.assignment_submissions;
DROP FUNCTION IF EXISTS academy.enforce_assignment_submission_update();

DROP TRIGGER IF EXISTS assignment_submissions_revision_scope_check ON academy.assignment_submissions;
DROP FUNCTION IF EXISTS academy.enforce_assignment_revision();

DROP TRIGGER IF EXISTS assignments_update_check ON academy.assignments;
DROP FUNCTION IF EXISTS academy.enforce_assignment_update();

DROP TRIGGER IF EXISTS assignments_scope_check ON academy.assignments;
DROP FUNCTION IF EXISTS academy.enforce_assignment_scope();

ALTER TABLE academy.assignment_submissions
    DROP CONSTRAINT IF EXISTS assignment_submissions_current_grade_fk,
    DROP CONSTRAINT IF EXISTS assignment_submissions_current_revision_fk;

DROP TABLE IF EXISTS academy.assignment_grades;
DROP TABLE IF EXISTS academy.assignment_submission_files;
DROP TABLE IF EXISTS academy.assignment_submission_revisions;
DROP TABLE IF EXISTS academy.assignment_submissions;
DROP TABLE IF EXISTS academy.assignments;

COMMIT;
