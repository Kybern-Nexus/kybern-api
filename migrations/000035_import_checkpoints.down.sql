BEGIN;
DROP TABLE shared.import_completions;
DROP TABLE shared.import_checkpoints;
DROP TABLE shared.import_runs;
DROP FUNCTION shared.validate_import_progress();
DROP FUNCTION shared.protect_import_journal();
COMMIT;
