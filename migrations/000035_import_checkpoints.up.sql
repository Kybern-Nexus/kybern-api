BEGIN;

CREATE TABLE shared.import_runs (
    id UUID PRIMARY KEY CHECK (id <> '00000000-0000-0000-0000-000000000000'),
    scope TEXT NOT NULL CHECK (scope ~ '^[a-z][a-z0-9_]{0,63}$'),
    intent_digest BYTEA NOT NULL CHECK (octet_length(intent_digest) = 32),
    source_rows BIGINT NOT NULL CHECK (source_rows >= 0),
    batch_size INTEGER NOT NULL CHECK (batch_size BETWEEN 1 AND 1000),
    created_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
);

CREATE TABLE shared.import_checkpoints (
    run_id UUID NOT NULL REFERENCES shared.import_runs(id),
    batch_number BIGINT NOT NULL CHECK (batch_number > 0),
    processed_rows BIGINT NOT NULL CHECK (processed_rows > 0),
    inserted_total BIGINT NOT NULL CHECK (inserted_total >= 0),
    replayed_total BIGINT NOT NULL CHECK (replayed_total >= 0),
    committed_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    PRIMARY KEY (run_id, batch_number),
    CHECK (inserted_total + replayed_total = processed_rows)
);

CREATE TABLE shared.import_completions (
    run_id UUID PRIMARY KEY REFERENCES shared.import_runs(id),
    completed_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
);

CREATE FUNCTION shared.protect_import_journal() RETURNS TRIGGER
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'import journal is append-only' USING ERRCODE = '23514';
END;
$$;

CREATE TRIGGER import_runs_immutable BEFORE UPDATE OR DELETE ON shared.import_runs
FOR EACH ROW EXECUTE FUNCTION shared.protect_import_journal();
CREATE TRIGGER import_checkpoints_immutable BEFORE UPDATE OR DELETE ON shared.import_checkpoints
FOR EACH ROW EXECUTE FUNCTION shared.protect_import_journal();
CREATE TRIGGER import_completions_immutable BEFORE UPDATE OR DELETE ON shared.import_completions
FOR EACH ROW EXECUTE FUNCTION shared.protect_import_journal();

CREATE FUNCTION shared.validate_import_progress() RETURNS TRIGGER
LANGUAGE plpgsql AS $$
DECLARE
    parent shared.import_runs%ROWTYPE;
    previous shared.import_checkpoints%ROWTYPE;
    previous_rows BIGINT;
BEGIN
    SELECT * INTO parent FROM shared.import_runs WHERE id=NEW.run_id FOR UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'import run does not exist' USING ERRCODE = '23503';
    END IF;
    SELECT * INTO previous FROM shared.import_checkpoints WHERE run_id=NEW.run_id
        ORDER BY batch_number DESC LIMIT 1;
    previous_rows := COALESCE(previous.processed_rows,0);
    IF TG_TABLE_NAME = 'import_completions' THEN
        IF previous_rows <> parent.source_rows THEN
            RAISE EXCEPTION 'import is incomplete' USING ERRCODE = '23514';
        END IF;
        RETURN NEW;
    END IF;
    IF EXISTS (SELECT 1 FROM shared.import_completions WHERE run_id=NEW.run_id)
       OR NEW.batch_number <> COALESCE(previous.batch_number,0)+1
       OR NEW.processed_rows <= previous_rows
       OR NEW.processed_rows > parent.source_rows
       OR NEW.processed_rows-previous_rows > parent.batch_size
       OR (NEW.processed_rows < parent.source_rows AND NEW.processed_rows-previous_rows <> parent.batch_size)
       OR NEW.inserted_total < COALESCE(previous.inserted_total,0)
       OR NEW.replayed_total < COALESCE(previous.replayed_total,0) THEN
        RAISE EXCEPTION 'invalid import checkpoint progression' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER import_checkpoint_progress BEFORE INSERT ON shared.import_checkpoints
FOR EACH ROW EXECUTE FUNCTION shared.validate_import_progress();
CREATE TRIGGER import_completion_progress BEFORE INSERT ON shared.import_completions
FOR EACH ROW EXECUTE FUNCTION shared.validate_import_progress();

COMMIT;
