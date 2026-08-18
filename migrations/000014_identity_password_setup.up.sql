BEGIN;

ALTER TABLE auth.one_time_secrets
    DROP CONSTRAINT one_time_secrets_purpose_check,
    ADD CONSTRAINT one_time_secrets_purpose_check
        CHECK (purpose IN (
            'invitation',
            'password_reset',
            'password_setup',
            'email_verification'
        ));

CREATE TABLE auth.password_setups (
    one_time_secret_id UUID PRIMARY KEY,
    user_id UUID NOT NULL,
    one_time_secret_purpose TEXT NOT NULL DEFAULT 'password_setup',
    normalized_email TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT password_setups_secret_fk
        FOREIGN KEY (one_time_secret_id, user_id, one_time_secret_purpose)
        REFERENCES auth.one_time_secrets (id, user_id, purpose)
        ON DELETE RESTRICT,
    CONSTRAINT password_setups_secret_purpose_check
        CHECK (one_time_secret_purpose = 'password_setup'),
    CONSTRAINT password_setups_user_fk
        FOREIGN KEY (user_id) REFERENCES auth.users (id) ON DELETE RESTRICT,
    CONSTRAINT password_setups_normalized_email_check
        CHECK (
            normalized_email = LOWER(normalized_email)
            AND normalized_email = BTRIM(normalized_email)
            AND CHAR_LENGTH(normalized_email) BETWEEN 3 AND 254
        )
);

CREATE INDEX idx_password_setups_user
    ON auth.password_setups (user_id, created_at);

COMMIT;
