BEGIN;

DROP TRIGGER IF EXISTS applications_accepted_enrollment_check ON academy.applications;
DROP TRIGGER IF EXISTS enrollments_accepted_application_check ON academy.enrollments;
DROP FUNCTION IF EXISTS academy.enforce_accepted_enrollment_application();

ALTER TABLE academy.applications
    DROP CONSTRAINT applications_timeline_check,
    DROP CONSTRAINT applications_status_check;

ALTER TABLE academy.applications
    ADD COLUMN started_at TIMESTAMPTZ,
    ADD COLUMN abandoned_at TIMESTAMPTZ,
    ADD COLUMN payment_confirmed_at TIMESTAMPTZ,
    ADD COLUMN expired_at TIMESTAMPTZ;

UPDATE academy.applications
SET started_at = submitted_at;

UPDATE academy.applications
SET payment_confirmed_at = COALESCE(decided_at, updated_at)
WHERE status = 'accepted';

UPDATE academy.applications
SET expired_at = COALESCE(decided_at, updated_at)
WHERE status = 'rejected';

UPDATE academy.applications
SET status = CASE status
    WHEN 'submitted' THEN 'payment_pending'
    WHEN 'accepted' THEN 'seat_confirmed'
    WHEN 'rejected' THEN 'expired'
    ELSE status
END;

ALTER TABLE academy.applications
    DROP COLUMN decided_at,
    DROP COLUMN decided_by_user_id,
    DROP COLUMN decision_reason,
    ALTER COLUMN started_at SET NOT NULL,
    ALTER COLUMN submitted_at DROP NOT NULL,
    ALTER COLUMN status SET DEFAULT 'draft',
    ADD CONSTRAINT applications_status_check
        CHECK (status IN ('draft', 'abandoned', 'payment_pending', 'seat_confirmed', 'expired', 'withdrawn')),
    ADD CONSTRAINT applications_timeline_check
        CHECK (
            updated_at >= created_at
            AND started_at BETWEEN created_at AND updated_at
            AND (submitted_at IS NULL OR submitted_at BETWEEN created_at AND updated_at)
            AND (abandoned_at IS NULL OR abandoned_at BETWEEN created_at AND updated_at)
            AND (payment_confirmed_at IS NULL OR payment_confirmed_at BETWEEN created_at AND updated_at)
            AND (expired_at IS NULL OR expired_at BETWEEN created_at AND updated_at)
            AND (withdrawn_at IS NULL OR withdrawn_at BETWEEN created_at AND updated_at)
            AND (
                (status = 'draft' AND submitted_at IS NULL AND abandoned_at IS NULL AND payment_confirmed_at IS NULL AND expired_at IS NULL AND withdrawn_at IS NULL)
                OR
                (status = 'abandoned' AND submitted_at IS NULL AND abandoned_at IS NOT NULL AND payment_confirmed_at IS NULL AND expired_at IS NULL AND withdrawn_at IS NULL)
                OR
                (status = 'payment_pending' AND submitted_at IS NOT NULL AND abandoned_at IS NULL AND payment_confirmed_at IS NULL AND expired_at IS NULL AND withdrawn_at IS NULL)
                OR
                (status = 'seat_confirmed' AND submitted_at IS NOT NULL AND abandoned_at IS NULL AND payment_confirmed_at IS NOT NULL AND expired_at IS NULL AND withdrawn_at IS NULL)
                OR
                (status = 'expired' AND submitted_at IS NOT NULL AND abandoned_at IS NULL AND payment_confirmed_at IS NULL AND expired_at IS NOT NULL AND withdrawn_at IS NULL)
                OR
                (status = 'withdrawn' AND submitted_at IS NOT NULL AND abandoned_at IS NULL AND payment_confirmed_at IS NULL AND expired_at IS NULL AND withdrawn_at IS NOT NULL)
            )
        );

CREATE INDEX idx_applications_inactive_drafts
    ON academy.applications (updated_at, id)
    WHERE status = 'draft';

CREATE INDEX idx_applications_abandoned_retention
    ON academy.applications (abandoned_at, id)
    WHERE status = 'abandoned';

CREATE TABLE academy.application_profiles (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    application_id UUID NOT NULL,
    first_name TEXT NOT NULL,
    last_name TEXT NOT NULL,
    phone TEXT NOT NULL,
    current_role_name TEXT NOT NULL,
    learning_goal TEXT NOT NULL,
    experience_level TEXT NOT NULL,
    has_laptop BOOLEAN,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT application_profiles_application_key UNIQUE (application_id),
    CONSTRAINT application_profiles_application_fk
        FOREIGN KEY (application_id) REFERENCES academy.applications (id) ON DELETE RESTRICT,
    CONSTRAINT application_profiles_text_check CHECK (
        first_name = BTRIM(first_name) AND CHAR_LENGTH(first_name) BETWEEN 0 AND 120
        AND last_name = BTRIM(last_name) AND CHAR_LENGTH(last_name) BETWEEN 0 AND 120
        AND phone = BTRIM(phone) AND CHAR_LENGTH(phone) BETWEEN 0 AND 32
        AND current_role_name = BTRIM(current_role_name) AND CHAR_LENGTH(current_role_name) BETWEEN 0 AND 160
        AND learning_goal = BTRIM(learning_goal) AND CHAR_LENGTH(learning_goal) BETWEEN 0 AND 2000
        AND experience_level = BTRIM(experience_level) AND CHAR_LENGTH(experience_level) BETWEEN 0 AND 64
    ),
    CONSTRAINT application_profiles_timeline_check CHECK (updated_at >= created_at)
);

CREATE TABLE academy.seat_reservations (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    application_id UUID NOT NULL,
    cohort_id UUID NOT NULL,
    course_id UUID NOT NULL,
    user_id UUID NOT NULL,
    status TEXT NOT NULL DEFAULT 'held',
    reserved_at TIMESTAMPTZ NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    confirmed_at TIMESTAMPTZ,
    expired_at TIMESTAMPTZ,
    released_at TIMESTAMPTZ,
    billing_event_id UUID,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT seat_reservations_application_hierarchy_user_fk
        FOREIGN KEY (application_id, cohort_id, course_id, user_id)
        REFERENCES academy.applications (id, cohort_id, course_id, applicant_user_id)
        ON DELETE RESTRICT,
    CONSTRAINT seat_reservations_status_check
        CHECK (status IN ('held', 'confirmed', 'expired', 'released')),
    CONSTRAINT seat_reservations_timeline_check CHECK (
        updated_at >= created_at
        AND reserved_at = created_at
        AND expires_at > reserved_at
        AND (confirmed_at IS NULL OR confirmed_at BETWEEN created_at AND updated_at)
        AND (expired_at IS NULL OR expired_at BETWEEN created_at AND updated_at)
        AND (released_at IS NULL OR released_at BETWEEN created_at AND updated_at)
        AND (
            (status = 'held' AND confirmed_at IS NULL AND expired_at IS NULL AND released_at IS NULL AND billing_event_id IS NULL)
            OR
            (status = 'confirmed' AND confirmed_at IS NOT NULL AND confirmed_at < expires_at AND expired_at IS NULL AND released_at IS NULL AND billing_event_id IS NOT NULL)
            OR
            (status = 'expired' AND confirmed_at IS NULL AND expired_at >= expires_at AND released_at IS NULL AND billing_event_id IS NULL)
            OR
            (status = 'released' AND confirmed_at IS NULL AND expired_at IS NULL AND released_at IS NOT NULL AND billing_event_id IS NULL)
        )
    )
);

CREATE UNIQUE INDEX idx_seat_reservations_active_application
    ON academy.seat_reservations (application_id)
    WHERE status IN ('held', 'confirmed');

CREATE UNIQUE INDEX idx_seat_reservations_billing_event
    ON academy.seat_reservations (billing_event_id)
    WHERE billing_event_id IS NOT NULL;

CREATE INDEX idx_seat_reservations_cohort_availability
    ON academy.seat_reservations (cohort_id, status, expires_at);

INSERT INTO academy.seat_reservations (
    application_id, cohort_id, course_id, user_id, status,
    reserved_at, expires_at, confirmed_at, expired_at, released_at,
    billing_event_id, created_at, updated_at
)
SELECT
    id, cohort_id, course_id, applicant_user_id,
    CASE status
        WHEN 'seat_confirmed' THEN 'confirmed'
        WHEN 'expired' THEN 'expired'
        WHEN 'withdrawn' THEN 'released'
        ELSE 'held'
    END,
    created_at,
    CASE
        WHEN status = 'seat_confirmed' THEN GREATEST(payment_confirmed_at + INTERVAL '1 microsecond', created_at + INTERVAL '1 microsecond')
        WHEN status = 'expired' THEN GREATEST(created_at + INTERVAL '1 microsecond', expired_at)
        WHEN status = 'withdrawn' THEN GREATEST(created_at + INTERVAL '1 microsecond', withdrawn_at)
        ELSE GREATEST(created_at + INTERVAL '30 minutes', updated_at + INTERVAL '1 microsecond')
    END,
    CASE WHEN status = 'seat_confirmed' THEN payment_confirmed_at END,
    CASE WHEN status = 'expired' THEN GREATEST(expired_at, created_at + INTERVAL '1 microsecond') END,
    CASE WHEN status = 'withdrawn' THEN withdrawn_at END,
    CASE WHEN status = 'seat_confirmed' THEN gen_random_uuid() END,
    created_at,
    updated_at
FROM academy.applications;

CREATE FUNCTION academy.enforce_application_seat_reservation()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    IF EXISTS (
        SELECT 1
        FROM academy.applications AS application
        WHERE (
            application.status = 'payment_pending'
            AND NOT EXISTS (
                SELECT 1 FROM academy.seat_reservations AS reservation
                WHERE reservation.application_id = application.id
                  AND reservation.status = 'held'
            )
        ) OR (
            application.status IN ('draft', 'abandoned')
            AND EXISTS (
                SELECT 1 FROM academy.seat_reservations AS reservation
                WHERE reservation.application_id = application.id
            )
        ) OR (
            application.status = 'seat_confirmed'
            AND NOT EXISTS (
                SELECT 1 FROM academy.seat_reservations AS reservation
                WHERE reservation.application_id = application.id
                  AND reservation.status = 'confirmed'
                  AND reservation.billing_event_id IS NOT NULL
            )
        ) OR (
            application.status IN ('expired', 'withdrawn')
            AND EXISTS (
                SELECT 1 FROM academy.seat_reservations AS reservation
                WHERE reservation.application_id = application.id
                  AND reservation.status IN ('held', 'confirmed')
            )
        )
    ) THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514',
            CONSTRAINT = 'applications_seat_reservation_check',
            MESSAGE = 'application status requires a matching seat reservation state';
    END IF;
    RETURN NULL;
END;
$$;

CREATE CONSTRAINT TRIGGER applications_seat_reservation_check
    AFTER INSERT OR UPDATE OR DELETE ON academy.applications
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW
    EXECUTE FUNCTION academy.enforce_application_seat_reservation();

CREATE CONSTRAINT TRIGGER seat_reservations_application_check
    AFTER INSERT OR UPDATE OR DELETE ON academy.seat_reservations
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW
    EXECUTE FUNCTION academy.enforce_application_seat_reservation();

CREATE FUNCTION academy.enforce_confirmed_enrollment_application()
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
        WHERE application.status <> 'seat_confirmed'
    ) THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514',
            CONSTRAINT = 'enrollments_confirmed_application_check',
            MESSAGE = 'enrollment requires a payment-confirmed seat';
    END IF;
    RETURN NULL;
END;
$$;

CREATE CONSTRAINT TRIGGER enrollments_confirmed_application_check
    AFTER INSERT OR UPDATE ON academy.enrollments
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW
    EXECUTE FUNCTION academy.enforce_confirmed_enrollment_application();

CREATE CONSTRAINT TRIGGER applications_confirmed_enrollment_check
    AFTER UPDATE OR DELETE ON academy.applications
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW
    EXECUTE FUNCTION academy.enforce_confirmed_enrollment_application();

COMMIT;
