BEGIN;
LOCK TABLE academy.legacy_assignment_files IN ACCESS EXCLUSIVE MODE;
DO $$ BEGIN
    IF EXISTS(SELECT 1 FROM academy.legacy_assignment_files) THEN
        RAISE EXCEPTION 'cannot erase historical assignment file bindings';
    END IF;
END $$;
DROP TABLE academy.legacy_assignment_files;
DROP FUNCTION academy.enforce_legacy_assignment_file_source();
COMMIT;
