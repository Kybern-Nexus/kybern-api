BEGIN;

CREATE TABLE consulting.leads (
    id UUID PRIMARY KEY,
    first_name TEXT NOT NULL,
    last_name TEXT NOT NULL,
    email TEXT NOT NULL,
    normalized_email TEXT NOT NULL,
    company TEXT NOT NULL DEFAULT '',
    role TEXT NOT NULL DEFAULT '',
    message TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'new',
    submission_digest BYTEA NOT NULL UNIQUE,
    payload_digest BYTEA NOT NULL,
    version BIGINT NOT NULL DEFAULT 1,
    submitted_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT consulting_leads_name_check CHECK (
        first_name = BTRIM(first_name) AND CHAR_LENGTH(first_name) BETWEEN 1 AND 100
        AND last_name = BTRIM(last_name) AND CHAR_LENGTH(last_name) BETWEEN 1 AND 100
    ),
    CONSTRAINT consulting_leads_email_check CHECK (
        email = BTRIM(email) AND CHAR_LENGTH(email) BETWEEN 3 AND 254
        AND normalized_email = LOWER(email)
    ),
    CONSTRAINT consulting_leads_company_role_check CHECK (
        company = BTRIM(company) AND CHAR_LENGTH(company) <= 200
        AND role = BTRIM(role) AND CHAR_LENGTH(role) <= 160
    ),
    CONSTRAINT consulting_leads_message_check CHECK (
        message = BTRIM(message) AND CHAR_LENGTH(message) BETWEEN 20 AND 5000
    ),
    CONSTRAINT consulting_leads_status_check CHECK (status = 'new'),
    CONSTRAINT consulting_leads_digest_check CHECK (
        OCTET_LENGTH(submission_digest) = 32 AND OCTET_LENGTH(payload_digest) = 32
    ),
    CONSTRAINT consulting_leads_version_check CHECK (version > 0),
    CONSTRAINT consulting_leads_timeline_check CHECK (updated_at >= submitted_at)
);

CREATE INDEX idx_consulting_leads_status_submitted
    ON consulting.leads (status, submitted_at, id);
CREATE INDEX idx_consulting_leads_normalized_email
    ON consulting.leads (normalized_email, submitted_at DESC);

CREATE FUNCTION consulting.protect_lead_intake() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        RAISE EXCEPTION 'consulting leads cannot be deleted'
            USING ERRCODE = '23514';
    END IF;
    IF NEW.id IS DISTINCT FROM OLD.id
       OR NEW.first_name IS DISTINCT FROM OLD.first_name
       OR NEW.last_name IS DISTINCT FROM OLD.last_name
       OR NEW.email IS DISTINCT FROM OLD.email
       OR NEW.normalized_email IS DISTINCT FROM OLD.normalized_email
       OR NEW.company IS DISTINCT FROM OLD.company
       OR NEW.role IS DISTINCT FROM OLD.role
       OR NEW.message IS DISTINCT FROM OLD.message
       OR NEW.submission_digest IS DISTINCT FROM OLD.submission_digest
       OR NEW.payload_digest IS DISTINCT FROM OLD.payload_digest
       OR NEW.submitted_at IS DISTINCT FROM OLD.submitted_at THEN
        RAISE EXCEPTION 'consulting lead intake is immutable'
            USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER consulting_leads_protect_intake
BEFORE UPDATE OR DELETE ON consulting.leads
FOR EACH ROW EXECUTE FUNCTION consulting.protect_lead_intake();

COMMIT;
