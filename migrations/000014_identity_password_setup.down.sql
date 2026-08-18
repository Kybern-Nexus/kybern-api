BEGIN;

DROP TABLE IF EXISTS auth.password_setups;

DELETE FROM auth.one_time_secrets
WHERE purpose = 'password_setup';

ALTER TABLE auth.one_time_secrets
    DROP CONSTRAINT one_time_secrets_purpose_check,
    ADD CONSTRAINT one_time_secrets_purpose_check
        CHECK (purpose IN (
            'invitation',
            'password_reset',
            'email_verification'
        ));

COMMIT;
