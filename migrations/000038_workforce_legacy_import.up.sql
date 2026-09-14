BEGIN;

CREATE TABLE workforce.legacy_import_receipts (
    member_id UUID PRIMARY KEY REFERENCES workforce.members(id),
    initial_digest BYTEA NOT NULL CHECK (octet_length(initial_digest)=32),
    imported_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
);
CREATE TABLE workforce.legacy_arm_import_receipts (
    arm_membership_id UUID PRIMARY KEY REFERENCES workforce.arm_memberships(id),
    member_id UUID NOT NULL REFERENCES workforce.legacy_import_receipts(member_id)
);
CREATE FUNCTION workforce.protect_legacy_import_receipt() RETURNS TRIGGER
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'workforce import receipt is immutable' USING ERRCODE = '23514';
END;
$$;
CREATE TRIGGER workforce_import_receipt_immutable
BEFORE UPDATE OR DELETE ON workforce.legacy_import_receipts
FOR EACH ROW EXECUTE FUNCTION workforce.protect_legacy_import_receipt();
CREATE TRIGGER workforce_arm_import_receipt_immutable
BEFORE UPDATE OR DELETE ON workforce.legacy_arm_import_receipts
FOR EACH ROW EXECUTE FUNCTION workforce.protect_legacy_import_receipt();

INSERT INTO auth.permissions(permission_key,name,description)
VALUES('workforce.legacy_import.apply','Import reviewed legacy workforce',
       'Apply signed Workforce roster rehearsals without issuing invitations or product grants.');
COMMIT;
