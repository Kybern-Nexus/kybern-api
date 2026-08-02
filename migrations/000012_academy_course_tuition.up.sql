BEGIN;

ALTER TABLE academy.courses
    ADD COLUMN tuition_amount_minor BIGINT NOT NULL DEFAULT 0,
    ADD CONSTRAINT courses_tuition_amount_minor_check
        CHECK (tuition_amount_minor >= 0);

COMMIT;
