BEGIN;

-- Academy owns these relationships. Billing IDs are assertions through domain
-- ports, not cross-schema foreign keys or fabricated live events.
CREATE TABLE academy.legacy_installment_enrollment_receipts (
    application_id UUID PRIMARY KEY REFERENCES academy.applications(id),
    enrollment_id UUID NOT NULL UNIQUE REFERENCES academy.enrollments(id),
    payment_id UUID NOT NULL UNIQUE,
    plan_id UUID NOT NULL UNIQUE,
    payer_user_id UUID NOT NULL,
    activated_at TIMESTAMPTZ NOT NULL,
    snapshot_at TIMESTAMPTZ NOT NULL,
    initial_lock_id UUID UNIQUE REFERENCES academy.enrollment_payment_locks(id),
    initial_installment_id UUID,
    initial_locked_at TIMESTAMPTZ,
    initial_digest BYTEA NOT NULL CHECK (octet_length(initial_digest)=32),
    imported_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    CHECK (activated_at <= snapshot_at AND snapshot_at <= imported_at),
    CHECK ((initial_lock_id IS NULL AND initial_installment_id IS NULL AND initial_locked_at IS NULL)
        OR (initial_lock_id IS NOT NULL AND initial_installment_id IS NOT NULL AND initial_locked_at IS NOT NULL
            AND initial_locked_at BETWEEN activated_at AND snapshot_at))
);

CREATE TRIGGER legacy_installment_enrollment_receipt_immutable BEFORE UPDATE OR DELETE
ON academy.legacy_installment_enrollment_receipts FOR EACH ROW
EXECUTE FUNCTION academy.protect_legacy_enrollment_receipt();

CREATE FUNCTION academy.enforce_legacy_installment_enrollment_receipt() RETURNS TRIGGER
LANGUAGE plpgsql AS $$
DECLARE
    current_application UUID;
    previous_application UUID;
BEGIN
    IF TG_TABLE_NAME='applications' THEN
        current_application := NEW.id;
        previous_application := OLD.id;
    ELSIF TG_TABLE_NAME='enrollment_payment_locks' THEN
        SELECT application_id INTO current_application FROM academy.enrollments WHERE id=NEW.enrollment_id;
        SELECT application_id INTO previous_application FROM academy.enrollments WHERE id=OLD.enrollment_id;
    ELSE
        current_application := NEW.application_id;
        IF TG_OP='UPDATE' THEN previous_application := OLD.application_id; END IF;
    END IF;
    IF TG_TABLE_NAME='legacy_installment_enrollment_receipts' THEN
      IF EXISTS(
        SELECT 1 FROM academy.enrollments e WHERE e.id=NEW.enrollment_id
          AND e.payment_lock_id IS DISTINCT FROM NEW.initial_lock_id
    ) THEN
        RAISE EXCEPTION 'initial installment lock does not match enrollment'
            USING ERRCODE='23514', CONSTRAINT='legacy_installment_enrollment_binding_check';
      END IF;
    END IF;
    IF EXISTS (
        SELECT 1 FROM academy.legacy_installment_enrollment_receipts r
        JOIN academy.applications a ON a.id=r.application_id
        JOIN academy.enrollments e ON e.id=r.enrollment_id
        LEFT JOIN academy.enrollment_payment_locks l ON l.id=r.initial_lock_id
        WHERE r.application_id IN (current_application,previous_application)
          AND (a.status<>'seat_confirmed' OR a.payment_plan<>'installments'
          OR a.applicant_user_id<>r.payer_user_id OR a.payment_confirmed_at IS DISTINCT FROM r.activated_at
          OR e.application_id<>a.id OR e.user_id<>a.applicant_user_id
          OR e.course_id<>a.course_id OR e.cohort_id<>a.cohort_id
          OR EXISTS(SELECT 1 FROM academy.seat_reservations s WHERE s.application_id=a.id)
          OR EXISTS(SELECT 1 FROM academy.legacy_enrollment_receipts f WHERE f.application_id=a.id)
          OR (r.initial_lock_id IS NOT NULL AND (l.id IS NULL OR l.enrollment_id<>e.id
              OR l.installment_id<>r.initial_installment_id OR l.locked_at IS DISTINCT FROM r.initial_locked_at
              OR l.created_at IS DISTINCT FROM r.initial_locked_at)))
    ) THEN
        RAISE EXCEPTION 'historical installment enrollment relationship changed'
            USING ERRCODE='23514', CONSTRAINT='legacy_installment_enrollment_binding_check';
    END IF;
    RETURN NULL;
END;
$$;
CREATE CONSTRAINT TRIGGER legacy_installment_enrollment_binding_check AFTER INSERT
ON academy.legacy_installment_enrollment_receipts DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION academy.enforce_legacy_installment_enrollment_receipt();
CREATE CONSTRAINT TRIGGER legacy_installment_application_binding_check AFTER UPDATE
ON academy.applications DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION academy.enforce_legacy_installment_enrollment_receipt();
CREATE CONSTRAINT TRIGGER legacy_installment_record_binding_check AFTER UPDATE
ON academy.enrollments DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION academy.enforce_legacy_installment_enrollment_receipt();
CREATE CONSTRAINT TRIGGER legacy_installment_lock_binding_check AFTER UPDATE
ON academy.enrollment_payment_locks DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION academy.enforce_legacy_installment_enrollment_receipt();
CREATE CONSTRAINT TRIGGER legacy_installment_reservation_binding_check AFTER INSERT OR UPDATE
ON academy.seat_reservations DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION academy.enforce_legacy_installment_enrollment_receipt();

CREATE OR REPLACE FUNCTION academy.enforce_application_seat_reservation()
RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM academy.applications a
        WHERE (a.status='payment_pending' AND NOT EXISTS(SELECT 1 FROM academy.seat_reservations s WHERE s.application_id=a.id AND s.status='held'))
           OR (a.status IN ('draft','abandoned') AND EXISTS(SELECT 1 FROM academy.seat_reservations s WHERE s.application_id=a.id))
           OR (a.status='seat_confirmed'
               AND NOT EXISTS(SELECT 1 FROM academy.seat_reservations s WHERE s.application_id=a.id AND s.status='confirmed' AND s.billing_event_id IS NOT NULL)
               AND NOT EXISTS(SELECT 1 FROM academy.legacy_enrollment_receipts r WHERE r.application_id=a.id)
               AND NOT EXISTS(SELECT 1 FROM academy.legacy_installment_enrollment_receipts r WHERE r.application_id=a.id))
           OR (a.status IN ('expired','withdrawn') AND EXISTS(SELECT 1 FROM academy.seat_reservations s WHERE s.application_id=a.id AND s.status IN ('held','confirmed')))
    ) THEN
        RAISE EXCEPTION 'application requires live reservation or bound historical provenance'
            USING ERRCODE='23514', CONSTRAINT='applications_seat_reservation_check';
    END IF;
    RETURN NULL;
END;
$$;
COMMIT;
