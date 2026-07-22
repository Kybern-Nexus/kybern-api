BEGIN;

CREATE TABLE auth.users (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    email TEXT NOT NULL,
    normalized_email TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending',
    status_changed_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    email_verified_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT users_normalized_email_key UNIQUE (normalized_email),
    CONSTRAINT users_email_trimmed_check
        CHECK (email = BTRIM(email)),
    CONSTRAINT users_email_length_check
        CHECK (CHAR_LENGTH(email) BETWEEN 3 AND 254),
    CONSTRAINT users_normalized_email_check
        CHECK (
            normalized_email = LOWER(email)
            AND normalized_email = BTRIM(normalized_email)
        ),
    CONSTRAINT users_status_check
        CHECK (status IN ('pending', 'active', 'suspended', 'deactivated')),
    CONSTRAINT users_timeline_check
        CHECK (
            updated_at >= created_at
            AND status_changed_at BETWEEN created_at AND updated_at
            AND (
                email_verified_at IS NULL
                OR email_verified_at BETWEEN created_at AND updated_at
            )
        )
);

CREATE INDEX idx_users_status
    ON auth.users (status, created_at);

CREATE TABLE auth.credentials (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL,
    kind TEXT NOT NULL DEFAULT 'password',
    password_algorithm TEXT NOT NULL,
    password_hash TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'active',
    must_change_at_next_login BOOLEAN NOT NULL DEFAULT FALSE,
    last_verified_at TIMESTAMPTZ,
    revoked_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT credentials_id_user_key UNIQUE (id, user_id),
    CONSTRAINT credentials_user_fk
        FOREIGN KEY (user_id) REFERENCES auth.users (id) ON DELETE RESTRICT,
    CONSTRAINT credentials_kind_check
        CHECK (kind = 'password'),
    CONSTRAINT credentials_password_algorithm_check
        CHECK (password_algorithm IN ('argon2id', 'bcrypt')),
    CONSTRAINT credentials_password_hash_length_check
        CHECK (CHAR_LENGTH(password_hash) BETWEEN 1 AND 1024),
    CONSTRAINT credentials_password_hash_format_check
        CHECK (
            (password_algorithm = 'argon2id' AND password_hash LIKE '$argon2id$%')
            OR
            (password_algorithm = 'bcrypt' AND password_hash ~ '^\$2[aby]\$')
        ),
    CONSTRAINT credentials_status_check
        CHECK (status IN ('active', 'revoked')),
    CONSTRAINT credentials_timeline_check
        CHECK (
            updated_at >= created_at
            AND (
                last_verified_at IS NULL
                OR last_verified_at BETWEEN created_at AND updated_at
            )
            AND (
                (status = 'active' AND revoked_at IS NULL)
                OR
                (
                    status = 'revoked'
                    AND revoked_at IS NOT NULL
                    AND revoked_at BETWEEN created_at AND updated_at
                )
            )
        )
);

CREATE INDEX idx_credentials_user
    ON auth.credentials (user_id, created_at);

CREATE UNIQUE INDEX uq_credentials_active_password_per_user
    ON auth.credentials (user_id)
    WHERE kind = 'password' AND status = 'active';

CREATE TABLE auth.roles (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    role_key TEXT NOT NULL,
    name TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    system BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT roles_role_key_key UNIQUE (role_key),
    CONSTRAINT roles_role_key_check
        CHECK (
            CHAR_LENGTH(role_key) <= 128
            AND POSITION('.' IN role_key) > 0
            AND role_key ~ '^[a-z][a-z0-9]*([._-][a-z0-9]+)+$'
        ),
    CONSTRAINT roles_name_check
        CHECK (
            name = BTRIM(name)
            AND CHAR_LENGTH(name) BETWEEN 1 AND 160
        ),
    CONSTRAINT roles_description_check
        CHECK (
            description = BTRIM(description)
            AND CHAR_LENGTH(description) <= 1000
        ),
    CONSTRAINT roles_timeline_check
        CHECK (updated_at >= created_at)
);

CREATE TABLE auth.permissions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    permission_key TEXT NOT NULL,
    name TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT permissions_permission_key_key UNIQUE (permission_key),
    CONSTRAINT permissions_permission_key_check
        CHECK (
            CHAR_LENGTH(permission_key) <= 128
            AND POSITION('.' IN permission_key) > 0
            AND permission_key ~ '^[a-z][a-z0-9]*([._-][a-z0-9]+)+$'
        ),
    CONSTRAINT permissions_name_check
        CHECK (
            name = BTRIM(name)
            AND CHAR_LENGTH(name) BETWEEN 1 AND 160
        ),
    CONSTRAINT permissions_description_check
        CHECK (
            description = BTRIM(description)
            AND CHAR_LENGTH(description) <= 1000
        ),
    CONSTRAINT permissions_timeline_check
        CHECK (updated_at >= created_at)
);

CREATE TABLE auth.role_permissions (
    role_id UUID NOT NULL,
    permission_id UUID NOT NULL,
    granted_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (role_id, permission_id),
    CONSTRAINT role_permissions_role_fk
        FOREIGN KEY (role_id) REFERENCES auth.roles (id) ON DELETE CASCADE,
    CONSTRAINT role_permissions_permission_fk
        FOREIGN KEY (permission_id) REFERENCES auth.permissions (id) ON DELETE CASCADE
);

CREATE INDEX idx_role_permissions_permission
    ON auth.role_permissions (permission_id, role_id);

CREATE TABLE auth.role_assignments (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL,
    role_id UUID NOT NULL,
    granted_by UUID,
    granted_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    expires_at TIMESTAMPTZ,
    revoked_at TIMESTAMPTZ,
    CONSTRAINT role_assignments_user_fk
        FOREIGN KEY (user_id) REFERENCES auth.users (id) ON DELETE RESTRICT,
    CONSTRAINT role_assignments_role_fk
        FOREIGN KEY (role_id) REFERENCES auth.roles (id) ON DELETE RESTRICT,
    CONSTRAINT role_assignments_granted_by_fk
        FOREIGN KEY (granted_by) REFERENCES auth.users (id) ON DELETE RESTRICT,
    CONSTRAINT role_assignments_timeline_check
        CHECK (
            (expires_at IS NULL OR expires_at > granted_at)
            AND (revoked_at IS NULL OR revoked_at >= granted_at)
        )
);

CREATE UNIQUE INDEX uq_role_assignments_unrevoked_user_role
    ON auth.role_assignments (user_id, role_id)
    WHERE revoked_at IS NULL;

CREATE INDEX idx_role_assignments_user_active
    ON auth.role_assignments (user_id, granted_at, expires_at)
    WHERE revoked_at IS NULL;

CREATE TABLE auth.session_families (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL,
    status TEXT NOT NULL DEFAULT 'active',
    revocation_reason TEXT,
    revoked_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT session_families_id_user_key UNIQUE (id, user_id),
    CONSTRAINT session_families_user_fk
        FOREIGN KEY (user_id) REFERENCES auth.users (id) ON DELETE RESTRICT,
    CONSTRAINT session_families_status_check
        CHECK (status IN ('active', 'revoked')),
    CONSTRAINT session_families_timeline_check
        CHECK (
            updated_at >= created_at
            AND (
                (
                    status = 'active'
                    AND revoked_at IS NULL
                    AND revocation_reason IS NULL
                )
                OR
                (
                    status = 'revoked'
                    AND revoked_at IS NOT NULL
                    AND revoked_at BETWEEN created_at AND updated_at
                    AND revocation_reason IS NOT NULL
                    AND revocation_reason = BTRIM(revocation_reason)
                    AND CHAR_LENGTH(revocation_reason) BETWEEN 1 AND 160
                )
            )
        )
);

CREATE INDEX idx_session_families_user_status
    ON auth.session_families (user_id, status, created_at);

CREATE TABLE auth.sessions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    family_id UUID NOT NULL,
    user_id UUID NOT NULL,
    authenticated_by UUID NOT NULL,
    secret_digest BYTEA NOT NULL,
    csrf_secret_digest BYTEA NOT NULL,
    status TEXT NOT NULL DEFAULT 'active',
    client_ip INET,
    user_agent TEXT NOT NULL DEFAULT '',
    last_seen_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    idle_expires_at TIMESTAMPTZ NOT NULL,
    absolute_expires_at TIMESTAMPTZ NOT NULL,
    superseded_at TIMESTAMPTZ,
    superseded_by_session_id UUID,
    revoked_at TIMESTAMPTZ,
    revocation_reason TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT sessions_id_family_key UNIQUE (id, family_id),
    CONSTRAINT sessions_secret_digest_key UNIQUE (secret_digest),
    CONSTRAINT sessions_csrf_secret_digest_key UNIQUE (csrf_secret_digest),
    CONSTRAINT sessions_family_user_fk
        FOREIGN KEY (family_id, user_id)
        REFERENCES auth.session_families (id, user_id)
        ON DELETE RESTRICT,
    CONSTRAINT sessions_credential_user_fk
        FOREIGN KEY (authenticated_by, user_id)
        REFERENCES auth.credentials (id, user_id)
        ON DELETE RESTRICT,
    CONSTRAINT sessions_replacement_family_fk
        FOREIGN KEY (superseded_by_session_id, family_id)
        REFERENCES auth.sessions (id, family_id)
        ON DELETE RESTRICT
        DEFERRABLE INITIALLY DEFERRED,
    CONSTRAINT sessions_secret_digest_length_check
        CHECK (OCTET_LENGTH(secret_digest) = 32),
    CONSTRAINT sessions_csrf_secret_digest_length_check
        CHECK (OCTET_LENGTH(csrf_secret_digest) = 32),
    CONSTRAINT sessions_distinct_digests_check
        CHECK (secret_digest <> csrf_secret_digest),
    CONSTRAINT sessions_status_check
        CHECK (status IN ('active', 'superseded', 'revoked')),
    CONSTRAINT sessions_user_agent_check
        CHECK (CHAR_LENGTH(user_agent) <= 512),
    CONSTRAINT sessions_expiry_check
        CHECK (
            last_seen_at BETWEEN created_at AND updated_at
            AND idle_expires_at > last_seen_at
            AND absolute_expires_at > created_at
            AND idle_expires_at <= absolute_expires_at
        ),
    CONSTRAINT sessions_terminal_state_check
        CHECK (
            (
                status = 'active'
                AND superseded_at IS NULL
                AND superseded_by_session_id IS NULL
                AND revoked_at IS NULL
                AND revocation_reason IS NULL
            )
            OR
            (
                status = 'superseded'
                AND superseded_at BETWEEN created_at AND updated_at
                AND superseded_by_session_id IS NOT NULL
                AND superseded_by_session_id <> id
                AND revoked_at IS NULL
                AND revocation_reason IS NULL
            )
            OR
            (
                status = 'revoked'
                AND superseded_at IS NULL
                AND superseded_by_session_id IS NULL
                AND revoked_at IS NOT NULL
                AND revoked_at BETWEEN created_at AND updated_at
                AND revocation_reason IS NOT NULL
                AND revocation_reason = BTRIM(revocation_reason)
                AND CHAR_LENGTH(revocation_reason) BETWEEN 1 AND 160
            )
        )
);

CREATE INDEX idx_sessions_user_status
    ON auth.sessions (user_id, status, created_at);

CREATE INDEX idx_sessions_family_status
    ON auth.sessions (family_id, status, created_at);

CREATE INDEX idx_sessions_active_expiry
    ON auth.sessions (idle_expires_at, absolute_expires_at)
    WHERE status = 'active';

CREATE TABLE auth.one_time_secrets (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id UUID NOT NULL,
    purpose TEXT NOT NULL,
    secret_digest BYTEA NOT NULL,
    status TEXT NOT NULL DEFAULT 'active',
    consumed_at TIMESTAMPTZ,
    revoked_at TIMESTAMPTZ,
    revocation_reason TEXT,
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT one_time_secrets_secret_digest_key UNIQUE (secret_digest),
    CONSTRAINT one_time_secrets_user_fk
        FOREIGN KEY (user_id) REFERENCES auth.users (id) ON DELETE RESTRICT,
    CONSTRAINT one_time_secrets_purpose_check
        CHECK (purpose IN ('invitation', 'password_reset', 'email_verification')),
    CONSTRAINT one_time_secrets_status_check
        CHECK (status IN ('active', 'consumed', 'revoked')),
    CONSTRAINT one_time_secrets_digest_length_check
        CHECK (OCTET_LENGTH(secret_digest) = 32),
    CONSTRAINT one_time_secrets_expiry_check
        CHECK (expires_at > created_at),
    CONSTRAINT one_time_secrets_terminal_state_check
        CHECK (
            updated_at >= created_at
            AND (
                (
                    status = 'active'
                    AND consumed_at IS NULL
                    AND revoked_at IS NULL
                    AND revocation_reason IS NULL
                )
                OR
                (
                    status = 'consumed'
                    AND consumed_at IS NOT NULL
                    AND consumed_at BETWEEN created_at AND updated_at
                    AND consumed_at < expires_at
                    AND revoked_at IS NULL
                    AND revocation_reason IS NULL
                )
                OR
                (
                    status = 'revoked'
                    AND consumed_at IS NULL
                    AND revoked_at IS NOT NULL
                    AND revoked_at BETWEEN created_at AND updated_at
                    AND revocation_reason IS NOT NULL
                    AND revocation_reason = BTRIM(revocation_reason)
                    AND CHAR_LENGTH(revocation_reason) BETWEEN 1 AND 160
                )
            )
        )
);

CREATE INDEX idx_one_time_secrets_user_purpose_active
    ON auth.one_time_secrets (user_id, purpose, created_at)
    WHERE status = 'active';

CREATE INDEX idx_one_time_secrets_active_expiry
    ON auth.one_time_secrets (expires_at)
    WHERE status = 'active';

COMMIT;
