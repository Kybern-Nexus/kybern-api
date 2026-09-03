BEGIN;

INSERT INTO auth.roles (
    id, role_key, name, description, system, created_at, updated_at
) VALUES (
    '32000000-0000-4000-8000-000000000001'::uuid,
    'workforce.member',
    'Workforce member',
    'Marks an Identity account created through Kybern workforce onboarding; grants no product access by itself.',
    TRUE,
    NOW(),
    NOW()
);

INSERT INTO auth.permissions (
    id, permission_key, name, description, created_at, updated_at
) VALUES
    (
        '32000000-0000-4000-8000-000000000002'::uuid,
        'workforce.member.invite',
        'Invite workforce members',
        'Issues and revokes invitations for Kybern workforce members.',
        NOW(),
        NOW()
    ),
    (
        '32000000-0000-4000-8000-000000000003'::uuid,
        'workforce.application_access.manage',
        'Manage workforce application access',
        'Grants and revokes coarse internal-application access for active Kybern workforce members.',
        NOW(),
        NOW()
    );

CREATE TABLE auth.staff_application_access_grants (
    id UUID PRIMARY KEY,
    user_id UUID NOT NULL,
    role_id UUID NOT NULL,
    permission_id UUID NOT NULL,
    role_assignment_id UUID NOT NULL,
    status TEXT NOT NULL,
    granted_by UUID NOT NULL,
    revoked_by UUID,
    granted_at TIMESTAMPTZ NOT NULL,
    revoked_at TIMESTAMPTZ,
    version BIGINT NOT NULL DEFAULT 1,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT staff_application_access_user_fk
        FOREIGN KEY (user_id) REFERENCES auth.users (id) ON DELETE RESTRICT,
    CONSTRAINT staff_application_access_role_fk
        FOREIGN KEY (role_id) REFERENCES auth.roles (id) ON DELETE RESTRICT,
    CONSTRAINT staff_application_access_permission_fk
        FOREIGN KEY (permission_id) REFERENCES auth.permissions (id) ON DELETE RESTRICT,
    CONSTRAINT staff_application_access_assignment_fk
        FOREIGN KEY (role_assignment_id) REFERENCES auth.role_assignments (id) ON DELETE RESTRICT,
    CONSTRAINT staff_application_access_granted_by_fk
        FOREIGN KEY (granted_by) REFERENCES auth.users (id) ON DELETE RESTRICT,
    CONSTRAINT staff_application_access_revoked_by_fk
        FOREIGN KEY (revoked_by) REFERENCES auth.users (id) ON DELETE RESTRICT,
    CONSTRAINT staff_application_access_assignment_key UNIQUE (role_assignment_id),
    CONSTRAINT staff_application_access_status_check
        CHECK (status IN ('active', 'revoked')),
    CONSTRAINT staff_application_access_version_check CHECK (version >= 1),
    CONSTRAINT staff_application_access_timeline_check CHECK (
        updated_at >= created_at
        AND granted_at BETWEEN created_at AND updated_at
        AND (
            (status = 'active' AND revoked_at IS NULL AND revoked_by IS NULL)
            OR
            (status = 'revoked' AND revoked_at IS NOT NULL AND revoked_by IS NOT NULL
                AND revoked_at BETWEEN granted_at AND updated_at)
        )
    )
);

CREATE UNIQUE INDEX uq_staff_application_access_active_user_permission
    ON auth.staff_application_access_grants (user_id, permission_id)
    WHERE status = 'active';

CREATE INDEX idx_staff_application_access_user_status
    ON auth.staff_application_access_grants (user_id, status, granted_at, id);

CREATE INDEX idx_staff_application_access_permission_status
    ON auth.staff_application_access_grants (permission_id, status, granted_at, id);

COMMIT;
