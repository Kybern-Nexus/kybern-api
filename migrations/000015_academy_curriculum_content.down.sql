BEGIN;

DROP TRIGGER IF EXISTS curriculum_content_required_check
    ON academy.curriculum_versions;
DROP FUNCTION IF EXISTS academy.enforce_curriculum_content_required();

DROP TRIGGER IF EXISTS curriculum_materials_editable_check
    ON academy.curriculum_materials;
DROP TRIGGER IF EXISTS curriculum_weeks_editable_check
    ON academy.curriculum_weeks;
DROP FUNCTION IF EXISTS academy.enforce_curriculum_content_editable();

DROP TABLE IF EXISTS academy.curriculum_materials;
DROP TABLE IF EXISTS academy.curriculum_weeks;

COMMIT;
