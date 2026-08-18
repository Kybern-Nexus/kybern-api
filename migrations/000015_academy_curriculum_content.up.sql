BEGIN;

CREATE TABLE academy.curriculum_weeks (
    id UUID PRIMARY KEY,
    curriculum_version_id UUID NOT NULL,
    position INTEGER NOT NULL,
    title TEXT NOT NULL,
    summary TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT curriculum_weeks_version_fk
        FOREIGN KEY (curriculum_version_id)
        REFERENCES academy.curriculum_versions (id)
        ON DELETE RESTRICT,
    CONSTRAINT curriculum_weeks_version_position_key
        UNIQUE (curriculum_version_id, position),
    CONSTRAINT curriculum_weeks_position_check
        CHECK (position BETWEEN 1 AND 104),
    CONSTRAINT curriculum_weeks_title_check
        CHECK (title = BTRIM(title) AND CHAR_LENGTH(title) BETWEEN 1 AND 200),
    CONSTRAINT curriculum_weeks_summary_check
        CHECK (summary = BTRIM(summary) AND CHAR_LENGTH(summary) <= 2000),
    CONSTRAINT curriculum_weeks_timeline_check
        CHECK (updated_at >= created_at)
);

CREATE INDEX idx_curriculum_weeks_version
    ON academy.curriculum_weeks (curriculum_version_id, position);

CREATE TABLE academy.curriculum_materials (
    id UUID PRIMARY KEY,
    curriculum_week_id UUID NOT NULL,
    position INTEGER NOT NULL,
    kind TEXT NOT NULL,
    title TEXT NOT NULL,
    url TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT curriculum_materials_week_fk
        FOREIGN KEY (curriculum_week_id)
        REFERENCES academy.curriculum_weeks (id)
        ON DELETE CASCADE,
    CONSTRAINT curriculum_materials_week_position_key
        UNIQUE (curriculum_week_id, position),
    CONSTRAINT curriculum_materials_position_check
        CHECK (position BETWEEN 1 AND 100),
    CONSTRAINT curriculum_materials_kind_check
        CHECK (kind IN ('link', 'document', 'video', 'repository')),
    CONSTRAINT curriculum_materials_title_check
        CHECK (title = BTRIM(title) AND CHAR_LENGTH(title) BETWEEN 1 AND 200),
    CONSTRAINT curriculum_materials_url_check
        CHECK (
            url = BTRIM(url)
            AND CHAR_LENGTH(url) BETWEEN 1 AND 2048
            AND url ~ '^https://'
        ),
    CONSTRAINT curriculum_materials_description_check
        CHECK (description = BTRIM(description) AND CHAR_LENGTH(description) <= 1000),
    CONSTRAINT curriculum_materials_timeline_check
        CHECK (updated_at >= created_at)
);

CREATE INDEX idx_curriculum_materials_week
    ON academy.curriculum_materials (curriculum_week_id, position);

CREATE FUNCTION academy.enforce_curriculum_content_editable()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
DECLARE
    parent_status TEXT;
BEGIN
    IF TG_TABLE_NAME = 'curriculum_weeks' THEN
        SELECT status INTO parent_status
        FROM academy.curriculum_versions
        WHERE id = COALESCE(NEW.curriculum_version_id, OLD.curriculum_version_id);
    ELSE
        SELECT version.status INTO parent_status
        FROM academy.curriculum_weeks AS week
        JOIN academy.curriculum_versions AS version
          ON version.id = week.curriculum_version_id
        WHERE week.id = COALESCE(NEW.curriculum_week_id, OLD.curriculum_week_id);
    END IF;

    IF parent_status IS NULL OR parent_status NOT IN ('draft', 'changes_requested') THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514',
            CONSTRAINT = 'curriculum_content_editable_check',
            MESSAGE = 'curriculum content can only change in draft or changes-requested state';
    END IF;
    RETURN COALESCE(NEW, OLD);
END;
$$;

CREATE TRIGGER curriculum_weeks_editable_check
    BEFORE INSERT OR UPDATE OR DELETE ON academy.curriculum_weeks
    FOR EACH ROW
    EXECUTE FUNCTION academy.enforce_curriculum_content_editable();

CREATE TRIGGER curriculum_materials_editable_check
    BEFORE INSERT OR UPDATE OR DELETE ON academy.curriculum_materials
    FOR EACH ROW
    EXECUTE FUNCTION academy.enforce_curriculum_content_editable();

CREATE FUNCTION academy.enforce_curriculum_content_required()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    IF NEW.status IN ('in_review', 'approved')
       AND NOT EXISTS (
           SELECT 1
           FROM academy.curriculum_weeks
           WHERE curriculum_version_id = NEW.id
       ) THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514',
            CONSTRAINT = 'curriculum_content_required_check',
            MESSAGE = 'submitted curriculum versions require at least one week';
    END IF;
    RETURN NULL;
END;
$$;

CREATE CONSTRAINT TRIGGER curriculum_content_required_check
    AFTER INSERT OR UPDATE OF status ON academy.curriculum_versions
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW
    EXECUTE FUNCTION academy.enforce_curriculum_content_required();

COMMIT;
