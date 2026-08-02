BEGIN;

ALTER TABLE academy.courses
    DROP CONSTRAINT courses_tuition_amount_minor_check,
    DROP COLUMN tuition_amount_minor;

COMMIT;
