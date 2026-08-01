BEGIN;

DROP TRIGGER IF EXISTS checkout_sessions_delete_check ON billing.checkout_sessions;
DROP FUNCTION IF EXISTS billing.prevent_checkout_session_delete();

DROP TRIGGER IF EXISTS checkout_sessions_update_check ON billing.checkout_sessions;
DROP FUNCTION IF EXISTS billing.enforce_checkout_session_update();

DROP TABLE IF EXISTS billing.checkout_sessions;

ALTER TABLE billing.transactions
    DROP CONSTRAINT IF EXISTS transactions_id_payment_provider_key;

COMMIT;
