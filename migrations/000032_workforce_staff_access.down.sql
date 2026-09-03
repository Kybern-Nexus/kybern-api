BEGIN;

ALTER TABLE auth.staff_application_access_grants
    DROP CONSTRAINT staff_application_access_assignment_fk;

DELETE FROM auth.role_assignments AS assignment
USING auth.staff_application_access_grants AS access_grant
WHERE assignment.id = access_grant.role_assignment_id;

DROP TABLE auth.staff_application_access_grants;

WITH deleted_staff_invitations AS (
    DELETE FROM auth.invitations AS invitation
    USING auth.roles AS role
    WHERE invitation.role_id = role.id
      AND role.role_key = 'workforce.member'
    RETURNING invitation.one_time_secret_id
)
DELETE FROM auth.one_time_secrets AS secret
USING deleted_staff_invitations AS invitation
WHERE secret.id = invitation.one_time_secret_id;

DELETE FROM auth.role_assignments AS assignment
USING auth.roles AS role
WHERE assignment.role_id = role.id
  AND role.role_key = 'workforce.member';

DELETE FROM auth.permissions
WHERE permission_key IN (
    'workforce.member.invite',
    'workforce.application_access.manage'
);

DELETE FROM auth.roles
WHERE role_key = 'workforce.member';

COMMIT;
