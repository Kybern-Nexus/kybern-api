BEGIN;

-- Remove granted permissions for these roles
DELETE FROM auth.role_permissions
WHERE role_id IN (
    SELECT id FROM auth.roles WHERE role_key IN ('platform.admin', 'academy.instructor')
);

-- Remove permissions created in this migration
DELETE FROM auth.permissions
WHERE permission_key IN (
    'identity.admin.invite',
    'academy.instructor.invite',
    'academy.cohort.administer',
    'academy.course.administer',
    'academy.enrollment.administer',
    'academy.curriculum.manage',
    'academy.curriculum.review',
    'academy.session.manage',
    'academy.assignment.manage',
    'academy.lab.manage',
    'academy.discussion.moderate'
);

-- Remove roles created in this migration
DELETE FROM auth.roles
WHERE role_key IN (
    'platform.admin',
    'academy.instructor'
);

COMMIT;
