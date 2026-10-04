BEGIN;
SET LOCAL lock_timeout='5s';
LOCK TABLE academy.legacy_installment_enrollment_receipts IN ACCESS EXCLUSIVE MODE;
DO $$ BEGIN
    IF EXISTS(SELECT 1 FROM academy.legacy_installment_enrollment_receipts) THEN
        RAISE EXCEPTION 'restore pre-import snapshot before reverting installment enrollment provenance' USING ERRCODE='23514';
    END IF;
END $$;
DROP TRIGGER legacy_installment_application_binding_check ON academy.applications;
DROP TRIGGER legacy_installment_record_binding_check ON academy.enrollments;
DROP TRIGGER legacy_installment_lock_binding_check ON academy.enrollment_payment_locks;
DROP TRIGGER legacy_installment_reservation_binding_check ON academy.seat_reservations;
DROP TABLE academy.legacy_installment_enrollment_receipts;
DROP FUNCTION academy.enforce_legacy_installment_enrollment_receipt();
CREATE OR REPLACE FUNCTION academy.enforce_application_seat_reservation()
RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM academy.applications a
        WHERE (a.status='payment_pending' AND NOT EXISTS(SELECT 1 FROM academy.seat_reservations s WHERE s.application_id=a.id AND s.status='held'))
           OR (a.status IN ('draft','abandoned') AND EXISTS(SELECT 1 FROM academy.seat_reservations s WHERE s.application_id=a.id))
           OR (a.status='seat_confirmed'
               AND NOT EXISTS(SELECT 1 FROM academy.seat_reservations s WHERE s.application_id=a.id AND s.status='confirmed' AND s.billing_event_id IS NOT NULL)
               AND NOT EXISTS(SELECT 1 FROM academy.legacy_enrollment_receipts r WHERE r.application_id=a.id))
           OR (a.status IN ('expired','withdrawn') AND EXISTS(SELECT 1 FROM academy.seat_reservations s WHERE s.application_id=a.id AND s.status IN ('held','confirmed')))
    ) THEN
        RAISE EXCEPTION 'application requires live reservation or bound historical provenance'
            USING ERRCODE='23514', CONSTRAINT='applications_seat_reservation_check';
    END IF;
    RETURN NULL;
END;
$$;
COMMIT;
