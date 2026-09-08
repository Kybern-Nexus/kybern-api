BEGIN;

CREATE TABLE shared.legacy_id_mappings (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    source_system TEXT NOT NULL,
    source_entity_type TEXT NOT NULL,
    source_id TEXT NOT NULL,
    target_entity_type TEXT NOT NULL,
    target_id UUID NOT NULL,
    mapping_method TEXT NOT NULL,
    created_by_run_id UUID NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT ck_legacy_id_mappings_source_system
        CHECK (
            octet_length(source_system) BETWEEN 1 AND 100
            AND source_system ~ '^[a-z][a-z0-9_-]*$'
        ),
    CONSTRAINT ck_legacy_id_mappings_source_entity_type
        CHECK (
            octet_length(source_entity_type) BETWEEN 1 AND 100
            AND source_entity_type ~ '^[a-z][a-z0-9_]*$'
        ),
    CONSTRAINT ck_legacy_id_mappings_source_id
        CHECK (
            octet_length(source_id) BETWEEN 1 AND 255
            AND source_id ~ '^[A-Za-z0-9][A-Za-z0-9._:-]*$'
        ),
    CONSTRAINT ck_legacy_id_mappings_target_entity_type
        CHECK (
            octet_length(target_entity_type) BETWEEN 3 AND 160
            AND target_entity_type ~ '^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$'
        ),
    CONSTRAINT ck_legacy_id_mappings_target_id
        CHECK (target_id <> '00000000-0000-0000-0000-000000000000'::uuid),
    CONSTRAINT ck_legacy_id_mappings_mapping_method
        CHECK (mapping_method IN ('generated', 'alias', 'synthetic')),
    CONSTRAINT ck_legacy_id_mappings_created_by_run_id
        CHECK (created_by_run_id <> '00000000-0000-0000-0000-000000000000'::uuid),
    CONSTRAINT uq_legacy_id_mappings_source_target_type
        UNIQUE (source_system, source_entity_type, source_id, target_entity_type)
);

CREATE INDEX idx_legacy_id_mappings_target
    ON shared.legacy_id_mappings (target_entity_type, target_id, source_system, source_entity_type, source_id);

CREATE INDEX idx_legacy_id_mappings_run
    ON shared.legacy_id_mappings (created_by_run_id, created_at, id);

COMMENT ON TABLE shared.legacy_id_mappings IS
    'Immutable V1-to-V2 identifier mappings used for repeatable migration and approved aliases.';
COMMENT ON COLUMN shared.legacy_id_mappings.source_id IS
    'Opaque legacy identifier only; personal data such as email addresses is prohibited by the format constraint.';

CREATE FUNCTION shared.prevent_legacy_id_mapping_mutation()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    RAISE EXCEPTION 'legacy ID mappings are immutable'
        USING ERRCODE = '23514';
END;
$$;

CREATE TRIGGER trg_legacy_id_mappings_immutable
BEFORE UPDATE OR DELETE ON shared.legacy_id_mappings
FOR EACH ROW
EXECUTE FUNCTION shared.prevent_legacy_id_mapping_mutation();

COMMIT;
