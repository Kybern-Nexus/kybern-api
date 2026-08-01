BEGIN;

DELETE FROM auth.roles
WHERE id = '00000000-0000-4000-8000-000000000011'::uuid
  AND role_key = 'academy.student'
  AND system = TRUE;

COMMIT;
