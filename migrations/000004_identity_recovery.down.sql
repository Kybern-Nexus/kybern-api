BEGIN;

DROP TABLE IF EXISTS auth.email_verifications;
DROP TABLE IF EXISTS auth.password_resets;

DROP INDEX IF EXISTS auth.uq_one_time_secrets_active_user_purpose;

ALTER TABLE auth.one_time_secrets
    DROP CONSTRAINT IF EXISTS one_time_secrets_id_user_purpose_key;

COMMIT;
