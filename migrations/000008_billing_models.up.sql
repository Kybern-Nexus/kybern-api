BEGIN;

CREATE TABLE billing.payments (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    payer_user_id UUID NOT NULL,
    purpose TEXT NOT NULL,
    subject_id UUID NOT NULL,
    amount_due_minor BIGINT NOT NULL,
    allocated_amount_minor BIGINT NOT NULL DEFAULT 0,
    currency TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending',
    status_changed_at TIMESTAMPTZ NOT NULL,
    paid_at TIMESTAMPTZ,
    cancelled_at TIMESTAMPTZ,
    cancellation_reason TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT payments_purpose_subject_key UNIQUE (purpose, subject_id),
    CONSTRAINT payments_id_currency_key UNIQUE (id, currency),
    CONSTRAINT payments_purpose_check
        CHECK (purpose = 'academy_enrollment'),
    CONSTRAINT payments_money_check
        CHECK (
            currency = 'NGN'
            AND amount_due_minor > 0
            AND allocated_amount_minor BETWEEN 0 AND amount_due_minor
        ),
    CONSTRAINT payments_status_check
        CHECK (status IN ('pending', 'partially_paid', 'paid', 'cancelled')),
    CONSTRAINT payments_timeline_check
        CHECK (
            updated_at >= created_at
            AND status_changed_at BETWEEN created_at AND updated_at
            AND (paid_at IS NULL OR paid_at BETWEEN created_at AND updated_at)
            AND (cancelled_at IS NULL OR cancelled_at BETWEEN created_at AND updated_at)
            AND (
                (
                    status = 'pending'
                    AND allocated_amount_minor = 0
                    AND paid_at IS NULL
                    AND cancelled_at IS NULL
                    AND cancellation_reason = ''
                )
                OR
                (
                    status = 'partially_paid'
                    AND allocated_amount_minor > 0
                    AND allocated_amount_minor < amount_due_minor
                    AND paid_at IS NULL
                    AND cancelled_at IS NULL
                    AND cancellation_reason = ''
                )
                OR
                (
                    status = 'paid'
                    AND allocated_amount_minor = amount_due_minor
                    AND paid_at IS NOT NULL
                    AND status_changed_at = paid_at
                    AND cancelled_at IS NULL
                    AND cancellation_reason = ''
                )
                OR
                (
                    status = 'cancelled'
                    AND allocated_amount_minor = 0
                    AND paid_at IS NULL
                    AND cancelled_at IS NOT NULL
                    AND status_changed_at = cancelled_at
                    AND cancellation_reason = BTRIM(cancellation_reason)
                    AND CHAR_LENGTH(cancellation_reason) BETWEEN 1 AND 500
                )
            )
        )
);

CREATE INDEX idx_payments_payer_created
    ON billing.payments (payer_user_id, created_at);

CREATE INDEX idx_payments_status_created
    ON billing.payments (status, created_at);

CREATE TABLE billing.transactions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    payment_id UUID NOT NULL,
    provider TEXT NOT NULL,
    provider_reference TEXT NOT NULL,
    provider_transaction_id TEXT,
    channel TEXT,
    amount_minor BIGINT NOT NULL,
    fee_minor BIGINT NOT NULL DEFAULT 0,
    currency TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending',
    status_changed_at TIMESTAMPTZ NOT NULL,
    succeeded_at TIMESTAMPTZ,
    failed_at TIMESTAMPTZ,
    failure_code TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT transactions_provider_reference_key
        UNIQUE (provider, provider_reference),
    CONSTRAINT transactions_identity_key
        UNIQUE (id, payment_id, amount_minor, currency),
    CONSTRAINT transactions_payment_currency_key
        UNIQUE (id, payment_id, currency),
    CONSTRAINT transactions_payment_currency_fk
        FOREIGN KEY (payment_id, currency)
        REFERENCES billing.payments (id, currency)
        ON DELETE RESTRICT,
    CONSTRAINT transactions_provider_check
        CHECK (provider IN ('paystack', 'manual')),
    CONSTRAINT transactions_provider_reference_check
        CHECK (
            CHAR_LENGTH(provider_reference) BETWEEN 1 AND 128
            AND provider_reference ~ '^[!-~]+$'
        ),
    CONSTRAINT transactions_money_check
        CHECK (
            currency = 'NGN'
            AND amount_minor > 0
            AND fee_minor BETWEEN 0 AND amount_minor
        ),
    CONSTRAINT transactions_status_check
        CHECK (status IN ('pending', 'succeeded', 'failed')),
    CONSTRAINT transactions_timeline_check
        CHECK (
            updated_at >= created_at
            AND status_changed_at BETWEEN created_at AND updated_at
            AND (succeeded_at IS NULL OR succeeded_at BETWEEN created_at AND updated_at)
            AND (failed_at IS NULL OR failed_at BETWEEN created_at AND updated_at)
            AND (
                (
                    status = 'pending'
                    AND provider_transaction_id IS NULL
                    AND channel IS NULL
                    AND fee_minor = 0
                    AND succeeded_at IS NULL
                    AND failed_at IS NULL
                    AND failure_code IS NULL
                )
                OR
                (
                    status = 'succeeded'
                    AND provider_transaction_id IS NOT NULL
                    AND CHAR_LENGTH(provider_transaction_id) BETWEEN 1 AND 128
                    AND provider_transaction_id ~ '^[!-~]+$'
                    AND channel ~ '^[a-z][a-z0-9]*([_-][a-z0-9]+)*$'
                    AND CHAR_LENGTH(channel) <= 64
                    AND succeeded_at IS NOT NULL
                    AND status_changed_at = succeeded_at
                    AND failed_at IS NULL
                    AND failure_code IS NULL
                )
                OR
                (
                    status = 'failed'
                    AND provider_transaction_id IS NULL
                    AND channel IS NULL
                    AND fee_minor = 0
                    AND succeeded_at IS NULL
                    AND failed_at IS NOT NULL
                    AND status_changed_at = failed_at
                    AND failure_code ~ '^[a-z][a-z0-9]*([_-][a-z0-9]+)*$'
                    AND CHAR_LENGTH(failure_code) <= 64
                )
            )
        )
);

CREATE INDEX idx_transactions_payment_status_created
    ON billing.transactions (payment_id, status, created_at);

CREATE UNIQUE INDEX uq_transactions_provider_transaction
    ON billing.transactions (provider, provider_transaction_id)
    WHERE provider_transaction_id IS NOT NULL;

CREATE TABLE billing.receipts (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    number TEXT NOT NULL,
    payment_id UUID NOT NULL,
    transaction_id UUID NOT NULL,
    amount_minor BIGINT NOT NULL,
    currency TEXT NOT NULL,
    issued_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT receipts_number_key UNIQUE (number),
    CONSTRAINT receipts_transaction_key UNIQUE (transaction_id),
    CONSTRAINT receipts_transaction_identity_fk
        FOREIGN KEY (transaction_id, payment_id, amount_minor, currency)
        REFERENCES billing.transactions (id, payment_id, amount_minor, currency)
        ON DELETE RESTRICT,
    CONSTRAINT receipts_number_check
        CHECK (
            CHAR_LENGTH(number) BETWEEN 8 AND 64
            AND number ~ '^[A-Z0-9]+(-[A-Z0-9]+)*$'
        ),
    CONSTRAINT receipts_money_check
        CHECK (currency = 'NGN' AND amount_minor > 0),
    CONSTRAINT receipts_timeline_check
        CHECK (issued_at = created_at)
);

CREATE INDEX idx_receipts_payment_issued
    ON billing.receipts (payment_id, issued_at);

CREATE TABLE billing.allocations (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    payment_id UUID NOT NULL,
    transaction_id UUID NOT NULL,
    amount_minor BIGINT NOT NULL,
    currency TEXT NOT NULL,
    allocated_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT allocations_transaction_identity_fk
        FOREIGN KEY (transaction_id, payment_id, currency)
        REFERENCES billing.transactions (id, payment_id, currency)
        ON DELETE RESTRICT,
    CONSTRAINT allocations_payment_currency_fk
        FOREIGN KEY (payment_id, currency)
        REFERENCES billing.payments (id, currency)
        ON DELETE RESTRICT,
    CONSTRAINT allocations_money_check
        CHECK (currency = 'NGN' AND amount_minor > 0),
    CONSTRAINT allocations_timeline_check
        CHECK (allocated_at = created_at)
);

CREATE INDEX idx_allocations_payment_allocated
    ON billing.allocations (payment_id, allocated_at);

CREATE INDEX idx_allocations_transaction_allocated
    ON billing.allocations (transaction_id, allocated_at);

CREATE FUNCTION billing.enforce_payment_update()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    IF (
        NEW.id,
        NEW.payer_user_id,
        NEW.purpose,
        NEW.subject_id,
        NEW.amount_due_minor,
        NEW.currency,
        NEW.created_at
    ) IS DISTINCT FROM (
        OLD.id,
        OLD.payer_user_id,
        OLD.purpose,
        OLD.subject_id,
        OLD.amount_due_minor,
        OLD.currency,
        OLD.created_at
    ) THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514',
            CONSTRAINT = 'payments_immutable_identity_check',
            MESSAGE = 'payment identity and obligation fields are immutable';
    END IF;

    IF NEW.updated_at < OLD.updated_at
       OR NEW.allocated_amount_minor < OLD.allocated_amount_minor THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514',
            CONSTRAINT = 'payments_monotonic_update_check',
            MESSAGE = 'payment time and allocation must be monotonic';
    END IF;

    IF OLD.status IN ('paid', 'cancelled') AND NEW IS DISTINCT FROM OLD THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514',
            CONSTRAINT = 'payments_terminal_immutable_check',
            MESSAGE = 'terminal payments are immutable';
    END IF;

    IF NOT (
        NEW.status = OLD.status
        OR (OLD.status = 'pending' AND NEW.status IN ('partially_paid', 'paid', 'cancelled'))
        OR (OLD.status = 'partially_paid' AND NEW.status IN ('partially_paid', 'paid'))
    ) THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514',
            CONSTRAINT = 'payments_transition_check',
            MESSAGE = 'invalid payment lifecycle transition';
    END IF;

    IF NEW.status = OLD.status
       AND NEW.status_changed_at IS DISTINCT FROM OLD.status_changed_at THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514',
            CONSTRAINT = 'payments_status_changed_at_check',
            MESSAGE = 'status_changed_at may change only with status';
    END IF;

    IF NEW.status <> OLD.status
       AND NEW.status_changed_at IS DISTINCT FROM NEW.updated_at THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514',
            CONSTRAINT = 'payments_status_transition_time_check',
            MESSAGE = 'a payment status transition must occur at updated_at';
    END IF;

    RETURN NEW;
END;
$$;

CREATE TRIGGER payments_update_check
    BEFORE UPDATE ON billing.payments
    FOR EACH ROW
    EXECUTE FUNCTION billing.enforce_payment_update();

CREATE FUNCTION billing.enforce_transaction_update()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    IF (
        NEW.id,
        NEW.payment_id,
        NEW.provider,
        NEW.provider_reference,
        NEW.amount_minor,
        NEW.currency,
        NEW.created_at
    ) IS DISTINCT FROM (
        OLD.id,
        OLD.payment_id,
        OLD.provider,
        OLD.provider_reference,
        OLD.amount_minor,
        OLD.currency,
        OLD.created_at
    ) THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514',
            CONSTRAINT = 'transactions_immutable_identity_check',
            MESSAGE = 'transaction identity and expected collection fields are immutable';
    END IF;

    IF OLD.status <> 'pending' AND NEW IS DISTINCT FROM OLD THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514',
            CONSTRAINT = 'transactions_terminal_immutable_check',
            MESSAGE = 'terminal transactions are immutable';
    END IF;

    IF OLD.status = 'pending'
       AND NEW.status NOT IN ('pending', 'succeeded', 'failed') THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514',
            CONSTRAINT = 'transactions_transition_check',
            MESSAGE = 'invalid transaction lifecycle transition';
    END IF;

    IF NEW.status = 'pending' AND NEW IS DISTINCT FROM OLD THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514',
            CONSTRAINT = 'transactions_pending_immutable_check',
            MESSAGE = 'pending transaction fields may change only at terminal transition';
    END IF;

    IF NEW.updated_at < OLD.updated_at THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514',
            CONSTRAINT = 'transactions_monotonic_update_check',
            MESSAGE = 'transaction time must be monotonic';
    END IF;

    RETURN NEW;
END;
$$;

CREATE TRIGGER transactions_update_check
    BEFORE UPDATE ON billing.transactions
    FOR EACH ROW
    EXECUTE FUNCTION billing.enforce_transaction_update();

CREATE FUNCTION billing.prevent_immutable_record_mutation()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    RAISE EXCEPTION USING
        ERRCODE = '23514',
        CONSTRAINT = TG_TABLE_NAME || '_immutable_check',
        MESSAGE = TG_TABLE_NAME || ' records are immutable';
END;
$$;

CREATE TRIGGER receipts_immutable_check
    BEFORE UPDATE OR DELETE ON billing.receipts
    FOR EACH ROW
    EXECUTE FUNCTION billing.prevent_immutable_record_mutation();

CREATE TRIGGER allocations_immutable_check
    BEFORE UPDATE OR DELETE ON billing.allocations
    FOR EACH ROW
    EXECUTE FUNCTION billing.prevent_immutable_record_mutation();

CREATE FUNCTION billing.enforce_receipt_integrity()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
DECLARE
    transaction_status TEXT;
    transaction_succeeded_at TIMESTAMPTZ;
BEGIN
    SELECT status, succeeded_at
    INTO transaction_status, transaction_succeeded_at
    FROM billing.transactions
    WHERE id = NEW.transaction_id;

    IF transaction_status IS DISTINCT FROM 'succeeded'
       OR transaction_succeeded_at IS NULL
       OR NEW.issued_at < transaction_succeeded_at THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514',
            CONSTRAINT = 'receipts_succeeded_transaction_check',
            MESSAGE = 'receipt requires a previously succeeded transaction';
    END IF;

    RETURN NEW;
END;
$$;

CREATE TRIGGER receipts_succeeded_transaction_check
    BEFORE INSERT ON billing.receipts
    FOR EACH ROW
    EXECUTE FUNCTION billing.enforce_receipt_integrity();

CREATE FUNCTION billing.enforce_allocation_insert()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
DECLARE
    transaction_status TEXT;
    transaction_succeeded_at TIMESTAMPTZ;
    transaction_amount BIGINT;
BEGIN
    SELECT status, succeeded_at, amount_minor
    INTO transaction_status, transaction_succeeded_at, transaction_amount
    FROM billing.transactions
    WHERE id = NEW.transaction_id
      AND payment_id = NEW.payment_id
      AND currency = NEW.currency;

    IF transaction_status IS DISTINCT FROM 'succeeded'
       OR transaction_succeeded_at IS NULL
       OR NEW.allocated_at < transaction_succeeded_at
       OR NEW.amount_minor > transaction_amount THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514',
            CONSTRAINT = 'allocations_succeeded_transaction_check',
            MESSAGE = 'allocation must use available funds from a previously succeeded transaction';
    END IF;

    RETURN NEW;
END;
$$;

CREATE TRIGGER allocations_succeeded_transaction_check
    BEFORE INSERT ON billing.allocations
    FOR EACH ROW
    EXECUTE FUNCTION billing.enforce_allocation_insert();

CREATE FUNCTION billing.enforce_payment_allocation_total()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
DECLARE
    payment_due BIGINT;
    payment_snapshot BIGINT;
    allocation_total NUMERIC;
BEGIN
    SELECT amount_due_minor, allocated_amount_minor
    INTO payment_due, payment_snapshot
    FROM billing.payments
    WHERE id = NEW.id
    FOR NO KEY UPDATE;

    SELECT COALESCE(SUM(amount_minor), 0)
    INTO allocation_total
    FROM billing.allocations
    WHERE payment_id = NEW.id;

    IF allocation_total > payment_due
       OR allocation_total <> payment_snapshot THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514',
            CONSTRAINT = 'payments_allocation_total_check',
            MESSAGE = 'payment allocation snapshot must equal its immutable ledger total';
    END IF;

    RETURN NULL;
END;
$$;

CREATE CONSTRAINT TRIGGER payments_allocation_total_check
    AFTER INSERT OR UPDATE ON billing.payments
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW
    EXECUTE FUNCTION billing.enforce_payment_allocation_total();

CREATE FUNCTION billing.enforce_allocation_totals()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
DECLARE
    payment_due BIGINT;
    payment_snapshot BIGINT;
    payment_total NUMERIC;
    transaction_amount BIGINT;
    transaction_total NUMERIC;
    transaction_status TEXT;
BEGIN
    SELECT amount_due_minor, allocated_amount_minor
    INTO payment_due, payment_snapshot
    FROM billing.payments
    WHERE id = NEW.payment_id
    FOR NO KEY UPDATE;

    SELECT amount_minor, status
    INTO transaction_amount, transaction_status
    FROM billing.transactions
    WHERE id = NEW.transaction_id
    FOR NO KEY UPDATE;

    SELECT COALESCE(SUM(amount_minor), 0)
    INTO payment_total
    FROM billing.allocations
    WHERE payment_id = NEW.payment_id;

    SELECT COALESCE(SUM(amount_minor), 0)
    INTO transaction_total
    FROM billing.allocations
    WHERE transaction_id = NEW.transaction_id;

    IF transaction_status IS DISTINCT FROM 'succeeded'
       OR payment_total > payment_due
       OR payment_total <> payment_snapshot
       OR transaction_total > transaction_amount THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514',
            CONSTRAINT = 'allocations_aggregate_total_check',
            MESSAGE = 'allocation totals exceed settled funds or diverge from the payment snapshot';
    END IF;

    RETURN NULL;
END;
$$;

CREATE CONSTRAINT TRIGGER allocations_aggregate_total_check
    AFTER INSERT ON billing.allocations
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW
    EXECUTE FUNCTION billing.enforce_allocation_totals();

COMMIT;
