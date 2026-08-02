BEGIN;

CREATE TABLE auth.applicant_sessions (
    id UUID PRIMARY KEY,
    user_id UUID NOT NULL,
    secret_digest BYTEA NOT NULL UNIQUE,
    csrf_digest BYTEA NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    revoked_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT applicant_sessions_user_fk
        FOREIGN KEY (user_id) REFERENCES auth.users (id) ON DELETE RESTRICT,
    CONSTRAINT applicant_sessions_secret_digest_check CHECK (OCTET_LENGTH(secret_digest) = 32),
    CONSTRAINT applicant_sessions_csrf_digest_check CHECK (OCTET_LENGTH(csrf_digest) = 32),
    CONSTRAINT applicant_sessions_timeline_check CHECK (
        expires_at > created_at
        AND (revoked_at IS NULL OR revoked_at BETWEEN created_at AND expires_at)
    )
);

CREATE INDEX idx_applicant_sessions_user_expiry
    ON auth.applicant_sessions (user_id, expires_at)
    WHERE revoked_at IS NULL;

CREATE TABLE auth.applicant_access_tokens (
    id UUID PRIMARY KEY,
    user_id UUID NOT NULL,
    secret_digest BYTEA NOT NULL UNIQUE,
    expires_at TIMESTAMPTZ NOT NULL,
    consumed_at TIMESTAMPTZ,
    revoked_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT applicant_access_tokens_user_fk
        FOREIGN KEY (user_id) REFERENCES auth.users (id) ON DELETE RESTRICT,
    CONSTRAINT applicant_access_tokens_secret_digest_check
        CHECK (OCTET_LENGTH(secret_digest) = 32),
    CONSTRAINT applicant_access_tokens_timeline_check CHECK (
        expires_at > created_at
        AND NOT (consumed_at IS NOT NULL AND revoked_at IS NOT NULL)
        AND (consumed_at IS NULL OR consumed_at BETWEEN created_at AND expires_at)
        AND (revoked_at IS NULL OR revoked_at BETWEEN created_at AND expires_at)
    )
);

CREATE INDEX idx_applicant_access_tokens_user_expiry
    ON auth.applicant_access_tokens (user_id, expires_at)
    WHERE consumed_at IS NULL AND revoked_at IS NULL;

COMMIT;
