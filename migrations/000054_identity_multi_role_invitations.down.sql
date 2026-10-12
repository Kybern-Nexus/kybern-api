BEGIN;

-- Never silently revoke invitations to force a rollback. Operators must finish
-- or explicitly revoke additional outstanding invitations first.
DROP INDEX auth.uq_one_time_secrets_active_user_purpose;
CREATE UNIQUE INDEX uq_one_time_secrets_active_user_purpose
    ON auth.one_time_secrets (user_id, purpose)
    WHERE status = 'active';

COMMIT;
