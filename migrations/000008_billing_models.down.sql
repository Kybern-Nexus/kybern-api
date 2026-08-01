BEGIN;

DROP TRIGGER IF EXISTS allocations_aggregate_total_check ON billing.allocations;
DROP FUNCTION IF EXISTS billing.enforce_allocation_totals();

DROP TRIGGER IF EXISTS payments_allocation_total_check ON billing.payments;
DROP FUNCTION IF EXISTS billing.enforce_payment_allocation_total();

DROP TRIGGER IF EXISTS allocations_succeeded_transaction_check ON billing.allocations;
DROP FUNCTION IF EXISTS billing.enforce_allocation_insert();

DROP TRIGGER IF EXISTS receipts_succeeded_transaction_check ON billing.receipts;
DROP FUNCTION IF EXISTS billing.enforce_receipt_integrity();

DROP TRIGGER IF EXISTS allocations_immutable_check ON billing.allocations;
DROP TRIGGER IF EXISTS receipts_immutable_check ON billing.receipts;
DROP FUNCTION IF EXISTS billing.prevent_immutable_record_mutation();

DROP TRIGGER IF EXISTS transactions_update_check ON billing.transactions;
DROP FUNCTION IF EXISTS billing.enforce_transaction_update();

DROP TRIGGER IF EXISTS payments_update_check ON billing.payments;
DROP FUNCTION IF EXISTS billing.enforce_payment_update();

DROP TABLE IF EXISTS billing.allocations;
DROP TABLE IF EXISTS billing.receipts;
DROP TABLE IF EXISTS billing.transactions;
DROP TABLE IF EXISTS billing.payments;

COMMIT;
