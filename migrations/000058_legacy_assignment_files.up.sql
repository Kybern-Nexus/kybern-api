BEGIN;
CREATE TABLE academy.legacy_assignment_files (
    id UUID PRIMARY KEY,
    result_id UUID NOT NULL REFERENCES academy.legacy_assignment_results(id),
    position INTEGER NOT NULL CHECK(position BETWEEN 1 AND 100),
    source_key TEXT NOT NULL CHECK(char_length(source_key) BETWEEN 1 AND 512),
    bucket TEXT NOT NULL CHECK(char_length(bucket) BETWEEN 3 AND 63),
    object_key TEXT NOT NULL UNIQUE CHECK(char_length(object_key) BETWEEN 1 AND 512 AND object_key LIKE 'legacy-imports/%'),
    filename TEXT NOT NULL CHECK(char_length(filename) BETWEEN 1 AND 255),
    content_type TEXT NOT NULL CHECK(char_length(content_type) BETWEEN 1 AND 100),
    size_bytes BIGINT NOT NULL CHECK(size_bytes BETWEEN 1 AND 52428800),
    sha256 TEXT NOT NULL CHECK(sha256 ~ '^[0-9a-f]{64}$'),
    copy_run_id UUID NOT NULL,
    copy_intent_digest BYTEA NOT NULL CHECK(octet_length(copy_intent_digest)=32),
    binding_run_id UUID NOT NULL REFERENCES shared.import_runs(id),
    binding_intent_digest BYTEA NOT NULL CHECK(octet_length(binding_intent_digest)=32),
    bound_by_user_id UUID NOT NULL,
    bound_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    UNIQUE(result_id,position)
);
CREATE FUNCTION academy.enforce_legacy_assignment_file_source() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM academy.legacy_assignment_results r,
             unnest((r.source_record->>'submission_file_keys')::text[]) WITH ORDINALITY k(key,position)
        WHERE r.id=NEW.result_id AND k.position=NEW.position AND k.key=NEW.source_key
    ) THEN RAISE EXCEPTION 'historical file must match its original submission key and position' USING ERRCODE='23514'; END IF;
    RETURN NULL;
END;
$$;
CREATE CONSTRAINT TRIGGER legacy_assignment_file_source AFTER INSERT ON academy.legacy_assignment_files
DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION academy.enforce_legacy_assignment_file_source();
CREATE TRIGGER legacy_assignment_file_immutable BEFORE UPDATE OR DELETE ON academy.legacy_assignment_files
FOR EACH ROW EXECUTE FUNCTION academy.prevent_class_session_history_mutation();
COMMIT;
