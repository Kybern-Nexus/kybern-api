BEGIN;

-- Complete the operational role created by migration 40. These permissions
-- already exist in their owning domains; legacy-import authority is excluded.
INSERT INTO auth.role_permissions (role_id, permission_id, granted_at)
SELECT r.id, p.id, NOW()
FROM auth.roles r
CROSS JOIN auth.permissions p
WHERE r.role_key = 'platform.admin'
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
  )
ON CONFLICT (role_id, permission_id) DO NOTHING;

COMMIT;
