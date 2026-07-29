BEGIN;

ALTER TABLE academy.applications
    ADD CONSTRAINT applications_course_applicant_key
        UNIQUE (course_id, applicant_user_id);

COMMIT;
