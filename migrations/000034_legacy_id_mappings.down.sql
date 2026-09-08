BEGIN;

DROP TABLE IF EXISTS shared.legacy_id_mappings;
DROP FUNCTION IF EXISTS shared.prevent_legacy_id_mapping_mutation();

COMMIT;
