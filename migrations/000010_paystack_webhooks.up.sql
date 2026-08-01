BEGIN;

CREATE TABLE billing.webhook_receipts (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    provider TEXT NOT NULL,
    event_type TEXT NOT NULL,
    provider_transaction_id TEXT NOT NULL,
    transaction_id UUID NOT NULL REFERENCES billing.transactions (id) ON DELETE RESTRICT,
    payload_sha256 BYTEA NOT NULL,
    received_at TIMESTAMPTZ NOT NULL,
    processed_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT webhook_receipts_event_key
        UNIQUE (provider, event_type, provider_transaction_id),
    CONSTRAINT webhook_receipts_provider_check CHECK (provider = 'paystack'),
    CONSTRAINT webhook_receipts_event_type_check CHECK (event_type = 'charge.success'),
    CONSTRAINT webhook_receipts_provider_transaction_check CHECK (
        CHAR_LENGTH(provider_transaction_id) BETWEEN 1 AND 128
        AND provider_transaction_id ~ '^[!-~]+$'
    ),
    CONSTRAINT webhook_receipts_payload_digest_check CHECK (OCTET_LENGTH(payload_sha256) = 32),
    CONSTRAINT webhook_receipts_timeline_check CHECK (processed_at >= received_at)
);

CREATE INDEX idx_webhook_receipts_transaction_received
    ON billing.webhook_receipts (transaction_id, received_at);

CREATE TRIGGER webhook_receipts_immutable_check
    BEFORE UPDATE OR DELETE ON billing.webhook_receipts
    FOR EACH ROW
    EXECUTE FUNCTION billing.prevent_immutable_record_mutation();

COMMIT;
