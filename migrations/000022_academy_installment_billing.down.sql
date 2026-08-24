BEGIN;

DROP TRIGGER IF EXISTS enrollment_payment_locks_current_check ON academy.enrollment_payment_locks;
DROP TRIGGER IF EXISTS enrollments_current_payment_lock_check ON academy.enrollments;
DROP FUNCTION IF EXISTS academy.enforce_current_payment_lock();

ALTER TABLE academy.enrollments
    DROP CONSTRAINT IF EXISTS enrollments_payment_lock_fk,
    DROP COLUMN IF EXISTS payment_lock_id;

DROP TABLE IF EXISTS academy.enrollment_payment_locks;

DROP TRIGGER IF EXISTS manual_payment_records_immutable_check ON billing.manual_payment_records;
DROP FUNCTION IF EXISTS billing.prevent_manual_payment_record_mutation();
DROP TABLE IF EXISTS billing.manual_payment_records;
DROP TABLE IF EXISTS billing.installments;
DROP TABLE IF EXISTS billing.installment_plans;

DROP TRIGGER IF EXISTS applications_payment_plan_update_check ON academy.applications;
DROP FUNCTION IF EXISTS academy.enforce_application_payment_plan_update();

ALTER TABLE academy.applications
    DROP CONSTRAINT IF EXISTS applications_payment_plan_check,
    DROP COLUMN IF EXISTS payment_plan;

ALTER TABLE academy.courses
    DROP CONSTRAINT IF EXISTS courses_installment_terms_check,
    DROP COLUMN IF EXISTS installment_grace_days,
    DROP COLUMN IF EXISTS installment_interval_days,
    DROP COLUMN IF EXISTS installment_count,
    DROP COLUMN IF EXISTS installment_initial_amount_minor,
    DROP COLUMN IF EXISTS installment_enabled;

DELETE FROM auth.permissions
WHERE id = '00000000-0000-4000-8000-000000000022'::uuid
  AND permission_key = 'billing.payment.record';

COMMIT;
