BEGIN;

ALTER TABLE auth.one_time_secrets
    ADD CONSTRAINT one_time_secrets_id_user_purpose_key
        UNIQUE (id, user_id, purpose);

CREATE UNIQUE INDEX uq_one_time_secrets_active_user_purpose
    ON auth.one_time_secrets (user_id, purpose)
    WHERE status = 'active';

CREATE TABLE auth.password_resets (
    one_time_secret_id UUID PRIMARY KEY,
    user_id UUID NOT NULL,
    one_time_secret_purpose TEXT NOT NULL DEFAULT 'password_reset',
    credential_id UUID NOT NULL,
    credential_updated_at TIMESTAMPTZ NOT NULL,
    normalized_email TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT password_resets_secret_fk
        FOREIGN KEY (one_time_secret_id, user_id, one_time_secret_purpose)
        REFERENCES auth.one_time_secrets (id, user_id, purpose)
        ON DELETE RESTRICT,
    CONSTRAINT password_resets_secret_purpose_check
        CHECK (one_time_secret_purpose = 'password_reset'),
    CONSTRAINT password_resets_credential_fk
        FOREIGN KEY (credential_id, user_id)
        REFERENCES auth.credentials (id, user_id)
        ON DELETE RESTRICT,
    CONSTRAINT password_resets_normalized_email_check
        CHECK (
            normalized_email = LOWER(normalized_email)
            AND normalized_email = BTRIM(normalized_email)
            AND CHAR_LENGTH(normalized_email) BETWEEN 3 AND 254
        )
);

CREATE INDEX idx_password_resets_credential
    ON auth.password_resets (credential_id, created_at);

CREATE TABLE auth.email_verifications (
    one_time_secret_id UUID PRIMARY KEY,
    user_id UUID NOT NULL,
    one_time_secret_purpose TEXT NOT NULL DEFAULT 'email_verification',
    normalized_email TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT email_verifications_secret_fk
        FOREIGN KEY (one_time_secret_id, user_id, one_time_secret_purpose)
        REFERENCES auth.one_time_secrets (id, user_id, purpose)
        ON DELETE RESTRICT,
    CONSTRAINT email_verifications_secret_purpose_check
        CHECK (one_time_secret_purpose = 'email_verification'),
    CONSTRAINT email_verifications_user_fk
        FOREIGN KEY (user_id) REFERENCES auth.users (id) ON DELETE RESTRICT,
    CONSTRAINT email_verifications_normalized_email_check
        CHECK (
            normalized_email = LOWER(normalized_email)
            AND normalized_email = BTRIM(normalized_email)
            AND CHAR_LENGTH(normalized_email) BETWEEN 3 AND 254
        )
);

CREATE INDEX idx_email_verifications_user
    ON auth.email_verifications (user_id, created_at);

COMMIT;
