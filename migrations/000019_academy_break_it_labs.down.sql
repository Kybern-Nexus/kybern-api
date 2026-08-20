BEGIN;

DROP TRIGGER IF EXISTS lab_winners_immutable_check ON academy.lab_winners;
DROP TRIGGER IF EXISTS lab_submission_reviews_immutable_check ON academy.lab_submission_reviews;
DROP TRIGGER IF EXISTS lab_submission_revisions_immutable_check ON academy.lab_submission_revisions;
DROP TRIGGER IF EXISTS lab_submissions_delete_check ON academy.lab_submissions;
DROP TRIGGER IF EXISTS break_it_labs_delete_check ON academy.break_it_labs;
DROP FUNCTION IF EXISTS academy.prevent_lab_history_mutation();
DROP TRIGGER IF EXISTS lab_winners_accepted_closed_check ON academy.lab_winners;
DROP FUNCTION IF EXISTS academy.enforce_lab_winner();
DROP TRIGGER IF EXISTS lab_submission_reviews_current_state_check ON academy.lab_submission_reviews;
DROP FUNCTION IF EXISTS academy.enforce_lab_review();
DROP TRIGGER IF EXISTS lab_submissions_update_check ON academy.lab_submissions;
DROP FUNCTION IF EXISTS academy.enforce_lab_submission_update();
DROP TRIGGER IF EXISTS lab_submissions_scope_check ON academy.lab_submissions;
DROP FUNCTION IF EXISTS academy.enforce_lab_submission_state();
DROP TRIGGER IF EXISTS lab_submissions_review_state_check ON academy.lab_submissions;
DROP FUNCTION IF EXISTS academy.enforce_lab_submission_review_state();
DROP TRIGGER IF EXISTS break_it_labs_update_check ON academy.break_it_labs;
DROP FUNCTION IF EXISTS academy.enforce_break_it_lab_update();
DROP TRIGGER IF EXISTS break_it_labs_scope_check ON academy.break_it_labs;
DROP FUNCTION IF EXISTS academy.enforce_break_it_lab_scope();

DROP TABLE academy.lab_winners;
ALTER TABLE academy.lab_submissions DROP CONSTRAINT lab_submissions_current_review_fk, DROP CONSTRAINT lab_submissions_current_revision_fk;
DROP TABLE academy.lab_submission_reviews;
DROP TABLE academy.lab_submission_revisions;
DROP TABLE academy.lab_submissions;
DROP TABLE academy.break_it_labs;

COMMIT;
