BEGIN;

ALTER TABLE academy.applications
    DROP CONSTRAINT applications_course_applicant_key;

COMMIT;
