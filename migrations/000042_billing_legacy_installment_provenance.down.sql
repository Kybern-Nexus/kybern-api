BEGIN;
SET LOCAL lock_timeout='5s';
LOCK TABLE billing.legacy_installment_receipts IN ACCESS EXCLUSIVE MODE;
DO $$ BEGIN
    IF EXISTS(SELECT 1 FROM billing.legacy_installment_receipts) THEN
        RAISE EXCEPTION 'restore pre-import target snapshot before reverting installment provenance' USING ERRCODE='23514';
    END IF;
END $$;
DROP TRIGGER installment_activation_causation_check ON billing.installment_plans;
DROP TABLE billing.legacy_installment_receipts;
DROP FUNCTION billing.enforce_installment_activation_causation();
DROP FUNCTION billing.protect_legacy_installment_receipt();
ALTER TABLE billing.installment_plans DROP CONSTRAINT installment_plans_timeline_check;
ALTER TABLE billing.installment_plans ADD CONSTRAINT installment_plans_timeline_check CHECK (
    updated_at>=created_at
    AND (activated_at IS NULL OR activated_at BETWEEN created_at AND updated_at)
    AND (completed_at IS NULL OR completed_at BETWEEN created_at AND updated_at)
    AND ((status='pending' AND activation_event_id IS NULL AND activated_at IS NULL AND completed_at IS NULL)
      OR (status='active' AND activation_event_id IS NOT NULL AND activated_at IS NOT NULL AND completed_at IS NULL)
      OR (status='paid' AND activation_event_id IS NOT NULL AND activated_at IS NOT NULL AND completed_at IS NOT NULL AND completed_at>=activated_at))
);
COMMIT;
