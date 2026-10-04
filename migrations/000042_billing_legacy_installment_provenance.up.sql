BEGIN;
CREATE TABLE billing.legacy_installment_receipts (
    plan_id UUID PRIMARY KEY REFERENCES billing.installment_plans(id),
    payment_id UUID NOT NULL UNIQUE REFERENCES billing.payments(id),
    initial_activated_at TIMESTAMPTZ,
    snapshot_at TIMESTAMPTZ NOT NULL,
    initial_digest BYTEA NOT NULL CHECK (octet_length(initial_digest)=32),
    imported_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    CHECK (snapshot_at <= imported_at),
    CHECK (initial_activated_at IS NULL OR initial_activated_at <= snapshot_at)
);
CREATE FUNCTION billing.protect_legacy_installment_receipt() RETURNS TRIGGER
LANGUAGE plpgsql AS $$ BEGIN
    RAISE EXCEPTION 'legacy installment receipt is immutable' USING ERRCODE='23514';
END $$;
CREATE TRIGGER legacy_installment_receipt_immutable BEFORE UPDATE OR DELETE
ON billing.legacy_installment_receipts FOR EACH ROW
EXECUTE FUNCTION billing.protect_legacy_installment_receipt();

ALTER TABLE billing.installment_plans DROP CONSTRAINT installment_plans_timeline_check;
ALTER TABLE billing.installment_plans ADD CONSTRAINT installment_plans_timeline_check CHECK (
    updated_at >= created_at
    AND (activated_at IS NULL OR activated_at BETWEEN created_at AND updated_at)
    AND (completed_at IS NULL OR completed_at BETWEEN created_at AND updated_at)
    AND ((status='pending' AND activation_event_id IS NULL AND activated_at IS NULL AND completed_at IS NULL)
      OR (status='active' AND activated_at IS NOT NULL AND completed_at IS NULL)
      OR (status='paid' AND activated_at IS NOT NULL AND completed_at IS NOT NULL AND completed_at>=activated_at))
);

-- Replace the immediate live-only event requirement with a deferred exact
-- live-event OR historical-receipt requirement. Never use a journal ID as event.
CREATE FUNCTION billing.enforce_installment_activation_causation() RETURNS TRIGGER
LANGUAGE plpgsql AS $$
DECLARE current_plan UUID;
BEGIN
    IF TG_TABLE_NAME='installment_plans' THEN current_plan:=NEW.id;
    ELSE current_plan:=NEW.plan_id; END IF;
    IF EXISTS (
        SELECT 1 FROM billing.installment_plans p
        LEFT JOIN billing.legacy_installment_receipts r ON r.plan_id=p.id
        WHERE p.id=current_plan AND (
            (r.plan_id IS NOT NULL AND r.payment_id<>p.payment_id)
            OR (r.initial_activated_at IS NOT NULL AND (
                p.status='pending' OR p.activation_event_id IS NOT NULL
                OR p.activated_at IS DISTINCT FROM r.initial_activated_at))
            OR (p.status<>'pending' AND p.activation_event_id IS NULL
                AND (r.initial_activated_at IS NULL OR p.activated_at IS DISTINCT FROM r.initial_activated_at))
        )
    ) THEN
        RAISE EXCEPTION 'installment activation requires exact live or historical causation'
            USING ERRCODE='23514',CONSTRAINT='installment_activation_causation_check';
    END IF;
    RETURN NULL;
END $$;
CREATE CONSTRAINT TRIGGER installment_activation_causation_check
AFTER INSERT OR UPDATE ON billing.installment_plans DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION billing.enforce_installment_activation_causation();
CREATE CONSTRAINT TRIGGER legacy_installment_activation_binding_check
AFTER INSERT ON billing.legacy_installment_receipts DEFERRABLE INITIALLY DEFERRED
FOR EACH ROW EXECUTE FUNCTION billing.enforce_installment_activation_causation();
COMMIT;
