BEGIN;
CREATE TABLE academy.migration_approvals (
    run_id UUID PRIMARY KEY,
    actor_id UUID NOT NULL,
    approved_at TIMESTAMPTZ NOT NULL,
    recorded_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    review_bytes BYTEA NOT NULL CHECK (octet_length(review_bytes) BETWEEN 1 AND 2097152),
    signature BYTEA NOT NULL CHECK (octet_length(signature)=64),
    review_key BYTEA NOT NULL CHECK (octet_length(review_key)=32),
    CHECK (approved_at <= recorded_at)
);
CREATE FUNCTION academy.protect_migration_approval() RETURNS TRIGGER
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'migration approval is immutable' USING ERRCODE = '23514';
END;
$$;
CREATE TRIGGER migration_approval_immutable BEFORE UPDATE OR DELETE ON academy.migration_approvals
FOR EACH ROW EXECUTE FUNCTION academy.protect_migration_approval();
INSERT INTO auth.permissions(permission_key,name,description)
VALUES('academy.legacy_approval.record','Record Academy migration approval',
'Persist signed migration-time approval evidence without importing courses or granting access.');
COMMIT;
