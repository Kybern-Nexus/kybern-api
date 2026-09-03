BEGIN;

DELETE FROM auth.permissions
WHERE permission_key IN (
    'workforce.member.read',
    'workforce.member.manage',
    'workforce.arm_membership.manage'
);

COMMIT;
