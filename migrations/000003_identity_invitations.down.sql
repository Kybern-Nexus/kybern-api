BEGIN;

DROP TABLE IF EXISTS auth.invitations;

ALTER TABLE auth.one_time_secrets
    DROP CONSTRAINT IF EXISTS one_time_secrets_id_purpose_key;

COMMIT;
