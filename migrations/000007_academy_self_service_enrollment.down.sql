BEGIN;

DROP INDEX IF EXISTS academy.idx_applications_abandoned_retention;
DROP INDEX IF EXISTS academy.idx_applications_inactive_drafts;

DROP TRIGGER IF EXISTS seat_reservations_application_check ON academy.seat_reservations;
DROP TRIGGER IF EXISTS applications_seat_reservation_check ON academy.applications;
DROP FUNCTION IF EXISTS academy.enforce_application_seat_reservation();

DROP TRIGGER IF EXISTS applications_confirmed_enrollment_check ON academy.applications;
DROP TRIGGER IF EXISTS enrollments_confirmed_application_check ON academy.enrollments;
DROP FUNCTION IF EXISTS academy.enforce_confirmed_enrollment_application();

DROP TABLE IF EXISTS academy.seat_reservations;
DROP TABLE IF EXISTS academy.application_profiles;

ALTER TABLE academy.applications
    DROP CONSTRAINT applications_timeline_check,
    DROP CONSTRAINT applications_status_check,
    ADD COLUMN decided_at TIMESTAMPTZ,
    ADD COLUMN decided_by_user_id UUID,
    ADD COLUMN decision_reason TEXT NOT NULL DEFAULT '';

UPDATE academy.applications
SET
    status = CASE status
        WHEN 'draft' THEN 'submitted'
        WHEN 'abandoned' THEN 'withdrawn'
        WHEN 'payment_pending' THEN 'submitted'
        WHEN 'seat_confirmed' THEN 'accepted'
        WHEN 'expired' THEN 'rejected'
        ELSE status
    END,
    decided_at = CASE
        WHEN status = 'seat_confirmed' THEN payment_confirmed_at
        WHEN status = 'expired' THEN expired_at
    END,
    decided_by_user_id = CASE
        WHEN status IN ('seat_confirmed', 'expired') THEN gen_random_uuid()
    END,
    submitted_at = COALESCE(submitted_at, started_at),
    withdrawn_at = CASE
        WHEN status = 'abandoned' THEN COALESCE(abandoned_at, updated_at)
        ELSE withdrawn_at
    END,
    decision_reason = CASE
        WHEN status = 'expired' THEN 'Payment window expired before seat confirmation.'
        ELSE ''
    END;

ALTER TABLE academy.applications
    ALTER COLUMN submitted_at SET NOT NULL,
    DROP COLUMN started_at,
    DROP COLUMN abandoned_at,
    DROP COLUMN payment_confirmed_at,
    DROP COLUMN expired_at,
    ALTER COLUMN status SET DEFAULT 'submitted',
    ADD CONSTRAINT applications_status_check
        CHECK (status IN ('submitted', 'accepted', 'rejected', 'withdrawn')),
    ADD CONSTRAINT applications_timeline_check
        CHECK (
            updated_at >= created_at
            AND submitted_at BETWEEN created_at AND updated_at
            AND (decided_at IS NULL OR decided_at BETWEEN created_at AND updated_at)
            AND (withdrawn_at IS NULL OR withdrawn_at BETWEEN created_at AND updated_at)
            AND (
                (status = 'submitted' AND decided_at IS NULL AND decided_by_user_id IS NULL AND decision_reason = '' AND withdrawn_at IS NULL)
                OR
                (status = 'accepted' AND decided_at IS NOT NULL AND decided_by_user_id IS NOT NULL AND decision_reason = '' AND withdrawn_at IS NULL)
                OR
                (status = 'rejected' AND decided_at IS NOT NULL AND decided_by_user_id IS NOT NULL AND decision_reason = BTRIM(decision_reason) AND CHAR_LENGTH(decision_reason) BETWEEN 1 AND 500 AND withdrawn_at IS NULL)
                OR
                (status = 'withdrawn' AND decided_at IS NULL AND decided_by_user_id IS NULL AND decision_reason = '' AND withdrawn_at IS NOT NULL)
            )
        );

CREATE FUNCTION academy.enforce_accepted_enrollment_application()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    IF EXISTS (
        SELECT 1
        FROM academy.enrollments AS enrollment
        JOIN academy.applications AS application
          ON application.id = enrollment.application_id
         AND application.cohort_id = enrollment.cohort_id
         AND application.course_id = enrollment.course_id
         AND application.applicant_user_id = enrollment.user_id
        WHERE application.status <> 'accepted'
    ) THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514',
            CONSTRAINT = 'enrollments_accepted_application_check',
            MESSAGE = 'enrollment requires an accepted application';
    END IF;
    RETURN NULL;
END;
$$;

CREATE CONSTRAINT TRIGGER enrollments_accepted_application_check
    AFTER INSERT OR UPDATE ON academy.enrollments
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW
    EXECUTE FUNCTION academy.enforce_accepted_enrollment_application();

CREATE CONSTRAINT TRIGGER applications_accepted_enrollment_check
    AFTER UPDATE OR DELETE ON academy.applications
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW
    EXECUTE FUNCTION academy.enforce_accepted_enrollment_application();

COMMIT;
