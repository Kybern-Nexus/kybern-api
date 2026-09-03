BEGIN;

INSERT INTO auth.permissions (
    id, permission_key, name, description, created_at, updated_at
) VALUES
    (
        '33000000-0000-4000-8000-000000000001'::uuid,
        'workforce.member.read',
        'Read workforce members',
        'Lists and reads Workforce members and their arm memberships.',
        NOW(),
        NOW()
    ),
    (
        '33000000-0000-4000-8000-000000000002'::uuid,
        'workforce.member.manage',
        'Manage workforce members',
        'Suspends, reactivates, and offboards Workforce members.',
        NOW(),
        NOW()
    ),
    (
        '33000000-0000-4000-8000-000000000003'::uuid,
        'workforce.arm_membership.manage',
        'Manage workforce arm memberships',
        'Assigns and ends Workforce business-arm memberships.',
        NOW(),
        NOW()
    );

COMMIT;
