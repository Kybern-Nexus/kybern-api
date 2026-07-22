BEGIN;

DROP TABLE IF EXISTS auth.one_time_secrets;
DROP TABLE IF EXISTS auth.sessions;
DROP TABLE IF EXISTS auth.session_families;
DROP TABLE IF EXISTS auth.role_assignments;
DROP TABLE IF EXISTS auth.role_permissions;
DROP TABLE IF EXISTS auth.permissions;
DROP TABLE IF EXISTS auth.roles;
DROP TABLE IF EXISTS auth.credentials;
DROP TABLE IF EXISTS auth.users;

COMMIT;
