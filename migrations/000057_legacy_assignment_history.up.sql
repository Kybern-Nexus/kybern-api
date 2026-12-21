BEGIN;

-- Read-only source evidence, deliberately separate from operational assignments
-- and grades: V1 did not retain original graders, grade times or scoring policy.
CREATE TABLE academy.legacy_assignment_definitions (
    id UUID PRIMARY KEY,
    source_id TEXT NOT NULL UNIQUE CHECK(source_id ~ '^[1-9][0-9]*$'),
    course_id UUID NOT NULL REFERENCES academy.courses(id),
    curriculum_version_id UUID NOT NULL,
    curriculum_week_id UUID NOT NULL,
    source_record JSONB NOT NULL CHECK(COALESCE(jsonb_typeof(source_record)='object' AND source_record->>'id'=source_id,false)),
    source_digest BYTEA NOT NULL CHECK(octet_length(source_digest)=32),
    review_digest BYTEA NOT NULL CHECK(octet_length(review_digest)=32),
    evidence_ref TEXT NOT NULL CHECK(char_length(evidence_ref) BETWEEN 1 AND 255),
    import_run_id UUID NOT NULL REFERENCES shared.import_runs(id),
    imported_by_user_id UUID NOT NULL,
    cutover_at TIMESTAMPTZ NOT NULL,
    reviewed_at TIMESTAMPTZ NOT NULL,
    imported_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    UNIQUE(id,course_id),
    UNIQUE(curriculum_week_id),
    FOREIGN KEY(curriculum_version_id,course_id) REFERENCES academy.curriculum_versions(id,course_id),
    FOREIGN KEY(curriculum_week_id,curriculum_version_id) REFERENCES academy.curriculum_weeks(id,curriculum_version_id),
    CHECK(cutover_at<reviewed_at AND reviewed_at<=imported_at)
);

CREATE TABLE academy.legacy_assignment_results (
    id UUID PRIMARY KEY,
    source_id UUID NOT NULL UNIQUE,
    definition_id UUID NOT NULL,
    enrollment_id UUID NOT NULL,
    course_id UUID NOT NULL,
    user_id UUID NOT NULL,
    submitted_at TIMESTAMPTZ NOT NULL,
    source_record JSONB NOT NULL CHECK(COALESCE(jsonb_typeof(source_record)='object' AND source_record->>'id'=source_id::text,false)),
    source_digest BYTEA NOT NULL CHECK(octet_length(source_digest)=32),
    review_digest BYTEA NOT NULL CHECK(octet_length(review_digest)=32),
    evidence_ref TEXT NOT NULL CHECK(char_length(evidence_ref) BETWEEN 1 AND 255),
    import_run_id UUID NOT NULL REFERENCES shared.import_runs(id),
    imported_by_user_id UUID NOT NULL,
    cutover_at TIMESTAMPTZ NOT NULL,
    reviewed_at TIMESTAMPTZ NOT NULL,
    imported_at TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    UNIQUE(definition_id,enrollment_id),
    FOREIGN KEY(definition_id,course_id) REFERENCES academy.legacy_assignment_definitions(id,course_id),
    FOREIGN KEY(enrollment_id,course_id,user_id) REFERENCES academy.enrollments(id,course_id,user_id),
    CHECK(submitted_at<=cutover_at AND cutover_at<reviewed_at AND reviewed_at<=imported_at)
);
CREATE INDEX legacy_assignment_results_owner ON academy.legacy_assignment_results(enrollment_id,submitted_at,id);

CREATE FUNCTION academy.enforce_legacy_assignment_scope() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_TABLE_NAME='legacy_assignment_definitions' THEN
        IF NOT EXISTS(SELECT 1 FROM academy.curriculum_versions v WHERE v.id=NEW.curriculum_version_id AND v.course_id=NEW.course_id AND v.status='approved') THEN
            RAISE EXCEPTION 'historical assignment requires exact approved curriculum' USING ERRCODE='23514';
        END IF;
    ELSE
        IF NOT EXISTS (
            SELECT 1 FROM academy.enrollments e JOIN academy.legacy_assignment_definitions d ON d.id=NEW.definition_id
            WHERE e.id=NEW.enrollment_id AND e.course_id=NEW.course_id AND e.user_id=NEW.user_id
              AND d.source_id=NEW.source_record->>'week_id'
              AND e.activated_at IS NOT NULL AND e.activated_at<=NEW.submitted_at
              AND (e.completed_at IS NULL OR NEW.submitted_at<=e.completed_at)
              AND (e.disqualified_at IS NULL OR NEW.submitted_at<e.disqualified_at)
              AND (e.cancelled_at IS NULL OR NEW.submitted_at<e.cancelled_at)
        ) THEN RAISE EXCEPTION 'historical assignment result has incompatible enrollment history' USING ERRCODE='23514'; END IF;
    END IF;
    RETURN NULL;
END;
$$;
CREATE CONSTRAINT TRIGGER legacy_assignment_definition_scope AFTER INSERT ON academy.legacy_assignment_definitions
DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION academy.enforce_legacy_assignment_scope();
CREATE CONSTRAINT TRIGGER legacy_assignment_result_scope AFTER INSERT ON academy.legacy_assignment_results
DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION academy.enforce_legacy_assignment_scope();
CREATE TRIGGER legacy_assignment_definition_immutable BEFORE UPDATE OR DELETE ON academy.legacy_assignment_definitions
FOR EACH ROW EXECUTE FUNCTION academy.prevent_class_session_history_mutation();
CREATE TRIGGER legacy_assignment_result_immutable BEFORE UPDATE OR DELETE ON academy.legacy_assignment_results
FOR EACH ROW EXECUTE FUNCTION academy.prevent_class_session_history_mutation();
COMMIT;
