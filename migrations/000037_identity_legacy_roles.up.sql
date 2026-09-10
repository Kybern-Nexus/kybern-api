BEGIN;
CREATE TABLE auth.legacy_role_import_receipts (
    assignment_id UUID PRIMARY KEY REFERENCES auth.role_assignments(id),
    user_id UUID NOT NULL REFERENCES auth.legacy_import_receipts(user_id),
    initial_digest BYTEA NOT NULL CHECK (octet_length(initial_digest) = 32),
    imported_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
);
CREATE TRIGGER identity_role_import_receipt_immutable
BEFORE UPDATE OR DELETE ON auth.legacy_role_import_receipts
FOR EACH ROW EXECUTE FUNCTION auth.protect_legacy_import_receipt();
INSERT INTO auth.permissions(permission_key,name,description)
VALUES ('identity.legacy_roles.apply','Import reviewed legacy role assignments',
        'Apply separately approved historical administrator/instructor grants; requires corresponding invitation authority.');
COMMIT;
