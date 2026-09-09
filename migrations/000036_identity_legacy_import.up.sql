BEGIN;

CREATE TABLE auth.legacy_import_receipts (
    user_id UUID PRIMARY KEY REFERENCES auth.users(id),
    initial_digest BYTEA NOT NULL CHECK (octet_length(initial_digest)=32),
    initial_credential_id UUID,
    imported_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    FOREIGN KEY (initial_credential_id,user_id) REFERENCES auth.credentials(id,user_id)
);

CREATE FUNCTION auth.protect_legacy_import_receipt() RETURNS TRIGGER
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'identity import receipt is immutable' USING ERRCODE = '23514';
END;
$$;
CREATE TRIGGER identity_import_receipt_immutable
BEFORE UPDATE OR DELETE ON auth.legacy_import_receipts
FOR EACH ROW EXECUTE FUNCTION auth.protect_legacy_import_receipt();

INSERT INTO auth.permissions(permission_key,name,description)
VALUES('identity.legacy_import.apply','Import reviewed legacy identities',
       'Apply signed Identity migration rehearsals; does not grant roles or Workforce access.');

COMMIT;
