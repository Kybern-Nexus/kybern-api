BEGIN;

INSERT INTO auth.roles (
    id,
    role_key,
    name,
    description,
    system,
    created_at,
    updated_at
) VALUES (
    '00000000-0000-4000-8000-000000000011'::uuid,
    'academy.student',
    'Academy student',
    'Learns through the Academy.',
    TRUE,
    TIMESTAMPTZ '2026-08-01 00:00:00+00',
    TIMESTAMPTZ '2026-08-01 00:00:00+00'
);

COMMIT;
