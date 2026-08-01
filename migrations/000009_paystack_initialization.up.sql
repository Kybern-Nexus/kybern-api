BEGIN;

ALTER TABLE billing.transactions
    ADD CONSTRAINT transactions_id_payment_provider_key
        UNIQUE (id, payment_id, provider);

CREATE TABLE billing.checkout_sessions (
    transaction_id UUID PRIMARY KEY,
    payment_id UUID NOT NULL,
    provider TEXT NOT NULL,
    authorization_url TEXT NOT NULL,
    access_code TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'active',
    consumed_at TIMESTAMPTZ,
    invalidated_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT checkout_sessions_provider_access_code_key
        UNIQUE (provider, access_code),
    CONSTRAINT checkout_sessions_transaction_identity_fk
        FOREIGN KEY (transaction_id, payment_id, provider)
        REFERENCES billing.transactions (id, payment_id, provider)
        ON DELETE RESTRICT,
    CONSTRAINT checkout_sessions_provider_check
        CHECK (provider = 'paystack'),
    CONSTRAINT checkout_sessions_authorization_url_check
        CHECK (
            CHAR_LENGTH(authorization_url) BETWEEN 1 AND 2048
            AND authorization_url ~ '^https://[^[:space:]]+$'
        ),
    CONSTRAINT checkout_sessions_access_code_check
        CHECK (
            CHAR_LENGTH(access_code) BETWEEN 1 AND 128
            AND access_code ~ '^[!-~]+$'
        ),
    CONSTRAINT checkout_sessions_status_check
        CHECK (status IN ('active', 'consumed', 'invalidated')),
    CONSTRAINT checkout_sessions_timeline_check
        CHECK (
            updated_at >= created_at
            AND (consumed_at IS NULL OR consumed_at BETWEEN created_at AND updated_at)
            AND (invalidated_at IS NULL OR invalidated_at BETWEEN created_at AND updated_at)
            AND (
                (status = 'active' AND consumed_at IS NULL AND invalidated_at IS NULL)
                OR
                (status = 'consumed' AND consumed_at IS NOT NULL AND invalidated_at IS NULL)
                OR
                (status = 'invalidated' AND consumed_at IS NULL AND invalidated_at IS NOT NULL)
            )
        )
);

CREATE UNIQUE INDEX uq_checkout_sessions_active_payment
    ON billing.checkout_sessions (payment_id)
    WHERE status = 'active';

CREATE INDEX idx_checkout_sessions_status_created
    ON billing.checkout_sessions (status, created_at);

CREATE FUNCTION billing.enforce_checkout_session_update()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    IF (
        NEW.transaction_id,
        NEW.payment_id,
        NEW.provider,
        NEW.authorization_url,
        NEW.access_code,
        NEW.created_at
    ) IS DISTINCT FROM (
        OLD.transaction_id,
        OLD.payment_id,
        OLD.provider,
        OLD.authorization_url,
        OLD.access_code,
        OLD.created_at
    ) THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514',
            CONSTRAINT = 'checkout_sessions_immutable_identity_check',
            MESSAGE = 'checkout session identity and provider response are immutable';
    END IF;

    IF OLD.status <> 'active' AND NEW IS DISTINCT FROM OLD THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514',
            CONSTRAINT = 'checkout_sessions_terminal_immutable_check',
            MESSAGE = 'terminal checkout sessions are immutable';
    END IF;

    IF OLD.status = 'active'
       AND NEW.status NOT IN ('active', 'consumed', 'invalidated') THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514',
            CONSTRAINT = 'checkout_sessions_transition_check',
            MESSAGE = 'invalid checkout session lifecycle transition';
    END IF;

    IF NEW.status = OLD.status AND NEW IS DISTINCT FROM OLD THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514',
            CONSTRAINT = 'checkout_sessions_active_immutable_check',
            MESSAGE = 'active checkout changes require a terminal transition';
    END IF;

    IF NEW.updated_at < OLD.updated_at THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514',
            CONSTRAINT = 'checkout_sessions_monotonic_update_check',
            MESSAGE = 'checkout session time must be monotonic';
    END IF;

    RETURN NEW;
END;
$$;

CREATE TRIGGER checkout_sessions_update_check
    BEFORE UPDATE ON billing.checkout_sessions
    FOR EACH ROW
    EXECUTE FUNCTION billing.enforce_checkout_session_update();

CREATE FUNCTION billing.prevent_checkout_session_delete()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    RAISE EXCEPTION USING
        ERRCODE = '23514',
        CONSTRAINT = 'checkout_sessions_delete_check',
        MESSAGE = 'checkout session history cannot be deleted';
END;
$$;

CREATE TRIGGER checkout_sessions_delete_check
    BEFORE DELETE ON billing.checkout_sessions
    FOR EACH ROW
    EXECUTE FUNCTION billing.prevent_checkout_session_delete();

COMMIT;
