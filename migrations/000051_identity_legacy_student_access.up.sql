BEGIN;
INSERT INTO auth.permissions(permission_key,name,description)
VALUES ('identity.legacy_student_access.apply','Import reviewed student access',
        'Grant separately approved student roles for proven imported paid enrollments; no account activation or onboarding delivery.');
COMMIT;
