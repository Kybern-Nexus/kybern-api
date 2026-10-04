BEGIN;

SET LOCAL lock_timeout = '5s';
LOCK TABLE academy.legacy_enrollment_receipts IN ACCESS EXCLUSIVE MODE;

-- Never erase historical causation and leave confirmed applications invalid.
-- Restore the pre-import target snapshot before rolling this migration back.
DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM academy.legacy_enrollment_receipts) THEN
        RAISE EXCEPTION 'restore the pre-import target snapshot before reverting enrollment provenance'
            USING ERRCODE = '23514';
    END IF;
END $$;

DROP TRIGGER legacy_enrollment_reservation_binding_check ON academy.seat_reservations;
DROP TRIGGER legacy_enrollment_record_binding_check ON academy.enrollments;
DROP TRIGGER legacy_enrollment_application_binding_check ON academy.applications;
DROP TABLE academy.legacy_enrollment_receipts;
DROP FUNCTION academy.enforce_legacy_enrollment_receipt();
DROP FUNCTION academy.protect_legacy_enrollment_receipt();

CREATE OR REPLACE FUNCTION academy.enforce_application_seat_reservation()
RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM academy.applications AS application
        WHERE (application.status = 'payment_pending' AND NOT EXISTS (
            SELECT 1 FROM academy.seat_reservations AS reservation
            WHERE reservation.application_id = application.id AND reservation.status = 'held'
        )) OR (application.status IN ('draft', 'abandoned') AND EXISTS (
            SELECT 1 FROM academy.seat_reservations AS reservation
            WHERE reservation.application_id = application.id
        )) OR (application.status = 'seat_confirmed' AND NOT EXISTS (
            SELECT 1 FROM academy.seat_reservations AS reservation
            WHERE reservation.application_id = application.id AND reservation.status = 'confirmed'
              AND reservation.billing_event_id IS NOT NULL
        )) OR (application.status IN ('expired', 'withdrawn') AND EXISTS (
            SELECT 1 FROM academy.seat_reservations AS reservation
            WHERE reservation.application_id = application.id AND reservation.status IN ('held', 'confirmed')
        ))
    ) THEN
        RAISE EXCEPTION USING ERRCODE = '23514',
            CONSTRAINT = 'applications_seat_reservation_check',
            MESSAGE = 'application status requires a matching seat reservation state';
    END IF;
    RETURN NULL;
END;
$$;
COMMIT;
