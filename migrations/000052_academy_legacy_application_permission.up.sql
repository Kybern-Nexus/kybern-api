BEGIN;
INSERT INTO auth.permissions(permission_key,name,description)
VALUES ('academy.legacy_application.apply','Import reviewed unpaid applications',
        'Rehearsal-only application/profile import for explicitly resolved Identity subjects; no payments, seats, roles or delivery.');
COMMIT;
