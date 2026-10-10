BEGIN;

-- Revoke only this operational permission set from platform.admin.
-- User role assignments, other roles, and permission catalogue rows remain.
DELETE FROM auth.role_permissions rp
USING auth.roles r, auth.permissions p
WHERE rp.role_id = r.id
  AND rp.permission_id = p.id
  AND r.role_key = 'platform.admin'
  AND p.permission_key IN (
      'academy.reporting.read',
      'academy.discipline.manage',
      'academy.graduation.manage',
      'billing.payment.record',
      'workforce.member.read',
      'workforce.member.manage',
      'workforce.member.invite',
      'workforce.arm_membership.manage',
      'workforce.application_access.manage',
      'consulting.lead.manage',
      'content.manage',
      'content.comment.moderate'
  );

COMMIT;
