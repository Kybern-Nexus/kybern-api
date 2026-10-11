BEGIN;
INSERT INTO auth.permissions(permission_key,name,description)
VALUES ('identity.legacy_applicant.apply','Provision reviewed legacy applicants',
        'Create pending, unverified, passwordless identities for reviewed unpaid application-only subjects; no roles, sessions or delivery.');
COMMIT;
