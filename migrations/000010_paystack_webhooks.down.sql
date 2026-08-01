BEGIN;

DROP TRIGGER IF EXISTS webhook_receipts_immutable_check ON billing.webhook_receipts;
DROP TABLE IF EXISTS billing.webhook_receipts;

COMMIT;
