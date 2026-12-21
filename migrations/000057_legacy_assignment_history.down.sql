BEGIN;
LOCK TABLE academy.legacy_assignment_definitions,academy.legacy_assignment_results IN ACCESS EXCLUSIVE MODE;
DO $$ BEGIN
    IF EXISTS(SELECT 1 FROM academy.legacy_assignment_definitions) OR EXISTS(SELECT 1 FROM academy.legacy_assignment_results) THEN
        RAISE EXCEPTION 'cannot erase imported historical assignment evidence';
    END IF;
END $$;
DROP TABLE academy.legacy_assignment_results;
DROP TABLE academy.legacy_assignment_definitions;
DROP FUNCTION academy.enforce_legacy_assignment_scope();
COMMIT;
