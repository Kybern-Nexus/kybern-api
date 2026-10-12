BEGIN;

-- Recovery secrets remain exclusive. Invitations are role-scoped and issued
-- under the shared email advisory lock and identity row lock in the store.
DROP INDEX auth.uq_one_time_secrets_active_user_purpose;
CREATE UNIQUE INDEX uq_one_time_secrets_active_user_purpose
    ON auth.one_time_secrets (user_id, purpose)
    WHERE status = 'active' AND purpose <> 'invitation';

COMMIT;
