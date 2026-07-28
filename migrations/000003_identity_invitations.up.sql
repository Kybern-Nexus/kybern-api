BEGIN;

ALTER TABLE auth.one_time_secrets
    ADD CONSTRAINT one_time_secrets_id_purpose_key UNIQUE (id, purpose);

CREATE TABLE auth.invitations (
    one_time_secret_id UUID PRIMARY KEY,
    one_time_secret_purpose TEXT NOT NULL DEFAULT 'invitation',
    role_id UUID NOT NULL,
    invited_by UUID NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT invitations_secret_fk
        FOREIGN KEY (one_time_secret_id, one_time_secret_purpose)
        REFERENCES auth.one_time_secrets (id, purpose) ON DELETE RESTRICT,
    CONSTRAINT invitations_secret_purpose_check
        CHECK (one_time_secret_purpose = 'invitation'),
    CONSTRAINT invitations_role_fk
        FOREIGN KEY (role_id) REFERENCES auth.roles (id) ON DELETE RESTRICT,
    CONSTRAINT invitations_invited_by_fk
        FOREIGN KEY (invited_by) REFERENCES auth.users (id) ON DELETE RESTRICT
);

CREATE INDEX idx_invitations_role
    ON auth.invitations (role_id, created_at);

CREATE INDEX idx_invitations_invited_by
    ON auth.invitations (invited_by, created_at);

COMMIT;
