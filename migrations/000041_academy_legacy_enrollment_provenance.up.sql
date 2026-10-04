BEGIN;

-- Historical settlement is not a live checkout reservation/payment event.
-- Billing references are validated through domain ports by the atomic importer;
-- no cross-schema foreign key or Billing SQL belongs in Academy.
CREATE TABLE academy.legacy_enrollment_receipts (
    application_id UUID PRIMARY KEY REFERENCES academy.applications(id),
    enrollment_id UUID NOT NULL UNIQUE REFERENCES academy.enrollments(id),
    payment_id UUID NOT NULL UNIQUE,
    payer_user_id UUID NOT NULL,
    amount_minor BIGINT NOT NULL CHECK (amount_minor > 0),
    currency TEXT NOT NULL CHECK (currency = 'NGN'),
    paid_at TIMESTAMPTZ NOT NULL,
    initial_digest BYTEA NOT NULL CHECK (octet_length(initial_digest) = 32),
    imported_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    CHECK (paid_at <= imported_at)
);

CREATE FUNCTION academy.protect_legacy_enrollment_receipt() RETURNS TRIGGER
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'legacy enrollment receipt is immutable' USING ERRCODE = '23514';
END;
$$;
CREATE TRIGGER legacy_enrollment_receipt_immutable BEFORE UPDATE OR DELETE
ON academy.legacy_enrollment_receipts FOR EACH ROW
EXECUTE FUNCTION academy.protect_legacy_enrollment_receipt();

CREATE FUNCTION academy.enforce_legacy_enrollment_receipt() RETURNS TRIGGER
LANGUAGE plpgsql AS $$
DECLARE
    current_application UUID;
    previous_application UUID;
BEGIN
    IF TG_TABLE_NAME = 'applications' THEN
        current_application := NEW.id;
        previous_application := OLD.id;
    ELSE
        current_application := NEW.application_id;
        IF TG_OP = 'UPDATE' THEN previous_application := OLD.application_id; END IF;
    END IF;
    IF EXISTS (
        SELECT 1 FROM academy.legacy_enrollment_receipts r
        JOIN academy.applications a ON a.id = r.application_id
        JOIN academy.enrollments e ON e.id = r.enrollment_id
        WHERE r.application_id IN (current_application, previous_application)
          AND (a.status <> 'seat_confirmed' OR a.payment_plan <> 'full'
           OR a.applicant_user_id <> r.payer_user_id
           OR a.payment_confirmed_at IS DISTINCT FROM r.paid_at
           OR e.application_id <> a.id OR e.user_id <> a.applicant_user_id
           OR e.course_id <> a.course_id OR e.cohort_id <> a.cohort_id
           OR e.payment_lock_id IS NOT NULL
           OR EXISTS (SELECT 1 FROM academy.seat_reservations s WHERE s.application_id = a.id))
    ) THEN
        RAISE EXCEPTION 'legacy enrollment receipt does not match its historical application/enrollment'
            USING ERRCODE = '23514', CONSTRAINT = 'legacy_enrollment_receipt_binding_check';
    END IF;
    RETURN NULL;
END;
$$;
CREATE CONSTRAINT TRIGGER legacy_enrollment_receipt_binding_check
AFTER INSERT ON academy.legacy_enrollment_receipts DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION academy.enforce_legacy_enrollment_receipt();
CREATE CONSTRAINT TRIGGER legacy_enrollment_application_binding_check
AFTER UPDATE ON academy.applications DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION academy.enforce_legacy_enrollment_receipt();
CREATE CONSTRAINT TRIGGER legacy_enrollment_record_binding_check
AFTER UPDATE ON academy.enrollments DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION academy.enforce_legacy_enrollment_receipt();
CREATE CONSTRAINT TRIGGER legacy_enrollment_reservation_binding_check
AFTER INSERT OR UPDATE ON academy.seat_reservations DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION academy.enforce_legacy_enrollment_receipt();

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
        ) AND NOT EXISTS (
            SELECT 1 FROM academy.legacy_enrollment_receipts AS receipt
            WHERE receipt.application_id = application.id
        )) OR (application.status IN ('expired', 'withdrawn') AND EXISTS (
            SELECT 1 FROM academy.seat_reservations AS reservation
            WHERE reservation.application_id = application.id AND reservation.status IN ('held', 'confirmed')
        ))
    ) THEN
        RAISE EXCEPTION USING ERRCODE = '23514',
            CONSTRAINT = 'applications_seat_reservation_check',
            MESSAGE = 'application status requires a matching seat reservation or historical import receipt';
    END IF;
    RETURN NULL;
END;
$$;

COMMIT;
