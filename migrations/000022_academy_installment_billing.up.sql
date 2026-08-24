BEGIN;

INSERT INTO auth.permissions (
    id,
    permission_key,
    name,
    description,
    created_at,
    updated_at
) VALUES (
    '00000000-0000-4000-8000-000000000022'::uuid,
    'billing.payment.record',
    'Record manual payments',
    'Records verified off-platform settlements against Billing obligations.',
    TIMESTAMPTZ '2026-08-01 00:00:00+00',
    TIMESTAMPTZ '2026-08-01 00:00:00+00'
);

ALTER TABLE academy.courses
    ADD COLUMN installment_enabled BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN installment_initial_amount_minor BIGINT,
    ADD COLUMN installment_count SMALLINT,
    ADD COLUMN installment_interval_days SMALLINT,
    ADD COLUMN installment_grace_days SMALLINT,
    ADD CONSTRAINT courses_installment_terms_check CHECK (
        (
            installment_enabled = FALSE
            AND installment_initial_amount_minor IS NULL
            AND installment_count IS NULL
            AND installment_interval_days IS NULL
            AND installment_grace_days IS NULL
        ) OR (
            installment_enabled = TRUE
            AND tuition_amount_minor > 1
            AND installment_initial_amount_minor BETWEEN 1 AND tuition_amount_minor - 1
            AND installment_count BETWEEN 2 AND 12
            AND installment_interval_days BETWEEN 7 AND 90
            AND installment_grace_days BETWEEN 0 AND 30
        )
    );

ALTER TABLE academy.applications
    ADD COLUMN payment_plan TEXT NOT NULL DEFAULT 'full',
    ADD CONSTRAINT applications_payment_plan_check
        CHECK (payment_plan IN ('full', 'installments'));

CREATE FUNCTION academy.enforce_application_payment_plan_update()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    IF OLD.status <> 'draft' AND NEW.payment_plan IS DISTINCT FROM OLD.payment_plan THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514',
            CONSTRAINT = 'applications_payment_plan_immutable_check',
            MESSAGE = 'the selected payment plan is immutable after submission';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER applications_payment_plan_update_check
    BEFORE UPDATE ON academy.applications
    FOR EACH ROW
    EXECUTE FUNCTION academy.enforce_application_payment_plan_update();

CREATE TABLE billing.installment_plans (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    payment_id UUID NOT NULL UNIQUE,
    cohort_starts_at TIMESTAMPTZ NOT NULL,
    initial_amount_minor BIGINT NOT NULL,
    installment_count SMALLINT NOT NULL,
    interval_days SMALLINT NOT NULL,
    grace_days SMALLINT NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending',
    activation_event_id UUID UNIQUE,
    activated_at TIMESTAMPTZ,
    completed_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT installment_plans_payment_fk
        FOREIGN KEY (payment_id) REFERENCES billing.payments (id) ON DELETE RESTRICT,
    CONSTRAINT installment_plans_terms_check CHECK (
        initial_amount_minor > 0
        AND installment_count BETWEEN 2 AND 12
        AND interval_days BETWEEN 7 AND 90
        AND grace_days BETWEEN 0 AND 30
    ),
    CONSTRAINT installment_plans_status_check
        CHECK (status IN ('pending', 'active', 'paid')),
    CONSTRAINT installment_plans_timeline_check CHECK (
        updated_at >= created_at
        AND (activated_at IS NULL OR activated_at BETWEEN created_at AND updated_at)
        AND (completed_at IS NULL OR completed_at BETWEEN created_at AND updated_at)
        AND (
            (status = 'pending' AND activation_event_id IS NULL AND activated_at IS NULL AND completed_at IS NULL)
            OR (status = 'active' AND activation_event_id IS NOT NULL AND activated_at IS NOT NULL AND completed_at IS NULL)
            OR (status = 'paid' AND activation_event_id IS NOT NULL AND activated_at IS NOT NULL AND completed_at IS NOT NULL AND completed_at >= activated_at)
        )
    )
);

CREATE TABLE billing.installments (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    plan_id UUID NOT NULL,
    sequence SMALLINT NOT NULL,
    amount_due_minor BIGINT NOT NULL,
    cumulative_due_minor BIGINT NOT NULL,
    due_at TIMESTAMPTZ,
    status TEXT NOT NULL DEFAULT 'scheduled',
    paid_at TIMESTAMPTZ,
    overdue_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT installments_plan_sequence_key UNIQUE (plan_id, sequence),
    CONSTRAINT installments_plan_fk
        FOREIGN KEY (plan_id) REFERENCES billing.installment_plans (id) ON DELETE RESTRICT,
    CONSTRAINT installments_amount_check CHECK (
        sequence BETWEEN 1 AND 12
        AND amount_due_minor > 0
        AND cumulative_due_minor >= amount_due_minor
    ),
    CONSTRAINT installments_status_check
        CHECK (status IN ('scheduled', 'due', 'overdue', 'paid')),
    CONSTRAINT installments_timeline_check CHECK (
        updated_at >= created_at
        AND (due_at IS NULL OR due_at >= created_at)
        AND (paid_at IS NULL OR paid_at BETWEEN created_at AND updated_at)
        AND (overdue_at IS NULL OR overdue_at BETWEEN created_at AND updated_at)
        AND (
            (status = 'scheduled' AND due_at IS NULL AND paid_at IS NULL AND overdue_at IS NULL)
            OR (status = 'due' AND due_at IS NOT NULL AND paid_at IS NULL AND overdue_at IS NULL)
            OR (status = 'overdue' AND due_at IS NOT NULL AND paid_at IS NULL AND overdue_at IS NOT NULL AND overdue_at >= due_at)
            OR (status = 'paid' AND due_at IS NOT NULL AND paid_at IS NOT NULL)
        )
    )
);

CREATE INDEX idx_installments_overdue_candidates
    ON billing.installments (due_at, id)
    WHERE status = 'due';

CREATE INDEX idx_installments_plan_sequence
    ON billing.installments (plan_id, sequence);

CREATE TABLE billing.manual_payment_records (
    transaction_id UUID PRIMARY KEY,
    recorded_by_user_id UUID NOT NULL,
    source TEXT NOT NULL,
    external_reference TEXT NOT NULL,
    received_at TIMESTAMPTZ NOT NULL,
    recorded_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT manual_payment_records_transaction_fk
        FOREIGN KEY (transaction_id) REFERENCES billing.transactions (id) ON DELETE RESTRICT,
    CONSTRAINT manual_payment_records_source_check
        CHECK (source IN ('bank_transfer', 'cash', 'pos', 'other')),
    CONSTRAINT manual_payment_records_reference_check CHECK (
        CHAR_LENGTH(external_reference) BETWEEN 1 AND 128
        AND external_reference ~ '^[!-~]+$'
    ),
    CONSTRAINT manual_payment_records_timeline_check CHECK (received_at <= recorded_at + INTERVAL '1 minute')
);

CREATE FUNCTION billing.prevent_manual_payment_record_mutation()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    RAISE EXCEPTION USING
        ERRCODE = '23514',
        CONSTRAINT = 'manual_payment_records_immutable_check',
        MESSAGE = 'manual payment audit records are immutable';
END;
$$;

CREATE TRIGGER manual_payment_records_immutable_check
    BEFORE UPDATE OR DELETE ON billing.manual_payment_records
    FOR EACH ROW
    EXECUTE FUNCTION billing.prevent_manual_payment_record_mutation();

ALTER TABLE academy.enrollments
    ADD COLUMN payment_lock_id UUID;

CREATE TABLE academy.enrollment_payment_locks (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    enrollment_id UUID NOT NULL,
    installment_id UUID NOT NULL UNIQUE,
    locked_at TIMESTAMPTZ NOT NULL,
    released_at TIMESTAMPTZ,
    released_by_event_id UUID,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT enrollment_payment_locks_enrollment_fk
        FOREIGN KEY (enrollment_id) REFERENCES academy.enrollments (id) ON DELETE RESTRICT,
    CONSTRAINT enrollment_payment_locks_timeline_check CHECK (
        created_at = locked_at
        AND updated_at >= created_at
        AND (
            (released_at IS NULL AND released_by_event_id IS NULL)
            OR (released_at BETWEEN created_at AND updated_at AND released_by_event_id IS NOT NULL)
        )
    )
);

CREATE UNIQUE INDEX uq_enrollment_payment_locks_active
    ON academy.enrollment_payment_locks (enrollment_id)
    WHERE released_at IS NULL;

ALTER TABLE academy.enrollments
    ADD CONSTRAINT enrollments_payment_lock_fk
        FOREIGN KEY (payment_lock_id)
        REFERENCES academy.enrollment_payment_locks (id)
        ON DELETE RESTRICT
        DEFERRABLE INITIALLY DEFERRED;

CREATE FUNCTION academy.enforce_current_payment_lock()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    IF EXISTS (
        SELECT 1
        FROM academy.enrollments AS enrollment
        LEFT JOIN academy.enrollment_payment_locks AS current_lock
          ON current_lock.id = enrollment.payment_lock_id
         AND current_lock.enrollment_id = enrollment.id
         AND current_lock.released_at IS NULL
        WHERE (
            enrollment.payment_lock_id IS NOT NULL
            AND current_lock.id IS NULL
        ) OR (
            enrollment.payment_lock_id IS NULL
            AND EXISTS (
                SELECT 1
                FROM academy.enrollment_payment_locks AS active_lock
                WHERE active_lock.enrollment_id = enrollment.id
                  AND active_lock.released_at IS NULL
            )
        )
    ) THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514',
            CONSTRAINT = 'enrollments_current_payment_lock_check',
            MESSAGE = 'enrollment payment lock pointer must match its active lock';
    END IF;
    RETURN NULL;
END;
$$;

CREATE CONSTRAINT TRIGGER enrollments_current_payment_lock_check
    AFTER INSERT OR UPDATE OR DELETE ON academy.enrollments
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW
    EXECUTE FUNCTION academy.enforce_current_payment_lock();

CREATE CONSTRAINT TRIGGER enrollment_payment_locks_current_check
    AFTER INSERT OR UPDATE OR DELETE ON academy.enrollment_payment_locks
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW
    EXECUTE FUNCTION academy.enforce_current_payment_lock();

COMMIT;
