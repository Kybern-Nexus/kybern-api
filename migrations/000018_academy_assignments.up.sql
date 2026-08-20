BEGIN;

CREATE TABLE academy.assignments (
    id UUID PRIMARY KEY,
    course_id UUID NOT NULL,
    curriculum_version_id UUID NOT NULL,
    curriculum_week_id UUID NOT NULL,
    position INTEGER NOT NULL,
    title TEXT NOT NULL,
    instructions TEXT NOT NULL,
    opens_at TIMESTAMPTZ NOT NULL,
    due_at TIMESTAMPTZ NOT NULL,
    maximum_score INTEGER NOT NULL,
    passing_score INTEGER NOT NULL,
    repository_required BOOLEAN NOT NULL,
    files_allowed BOOLEAN NOT NULL,
    maximum_files INTEGER NOT NULL,
    created_by_user_id UUID NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT assignments_id_course_key UNIQUE (id, course_id),
    CONSTRAINT assignments_week_position_key UNIQUE (curriculum_week_id, position),
    CONSTRAINT assignments_course_fk
        FOREIGN KEY (course_id) REFERENCES academy.courses (id) ON DELETE RESTRICT,
    CONSTRAINT assignments_version_course_fk
        FOREIGN KEY (curriculum_version_id, course_id)
        REFERENCES academy.curriculum_versions (id, course_id) ON DELETE RESTRICT,
    CONSTRAINT assignments_week_version_fk
        FOREIGN KEY (curriculum_week_id, curriculum_version_id)
        REFERENCES academy.curriculum_weeks (id, curriculum_version_id) ON DELETE RESTRICT,
    CONSTRAINT assignments_position_check CHECK (position BETWEEN 1 AND 20),
    CONSTRAINT assignments_title_check
        CHECK (title = BTRIM(title) AND CHAR_LENGTH(title) BETWEEN 1 AND 200),
    CONSTRAINT assignments_instructions_check
        CHECK (instructions = BTRIM(instructions) AND CHAR_LENGTH(instructions) BETWEEN 1 AND 20000),
    CONSTRAINT assignments_window_check CHECK (due_at > opens_at),
    CONSTRAINT assignments_score_check
        CHECK (maximum_score BETWEEN 1 AND 1000 AND passing_score BETWEEN 0 AND maximum_score),
    CONSTRAINT assignments_file_policy_check
        CHECK (
            maximum_files BETWEEN 0 AND 10
            AND files_allowed = (maximum_files > 0)
            AND (repository_required OR files_allowed)
        ),
    CONSTRAINT assignments_timeline_check
        CHECK (created_at <= updated_at AND updated_at < opens_at)
);

CREATE INDEX idx_assignments_course_window
    ON academy.assignments (course_id, opens_at, due_at, id);

CREATE TABLE academy.assignment_submissions (
    id UUID PRIMARY KEY,
    assignment_id UUID NOT NULL,
    enrollment_id UUID NOT NULL,
    course_id UUID NOT NULL,
    user_id UUID NOT NULL,
    current_revision_id UUID NOT NULL,
    current_grade_id UUID,
    status TEXT NOT NULL,
    revision_count INTEGER NOT NULL,
    submitted_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT assignment_submissions_id_assignment_key UNIQUE (id, assignment_id),
    CONSTRAINT assignment_submissions_assignment_enrollment_key UNIQUE (assignment_id, enrollment_id),
    CONSTRAINT assignment_submissions_assignment_user_key UNIQUE (assignment_id, user_id),
    CONSTRAINT assignment_submissions_assignment_course_fk
        FOREIGN KEY (assignment_id, course_id)
        REFERENCES academy.assignments (id, course_id) ON DELETE RESTRICT,
    CONSTRAINT assignment_submissions_enrollment_scope_fk
        FOREIGN KEY (enrollment_id, course_id, user_id)
        REFERENCES academy.enrollments (id, course_id, user_id) ON DELETE RESTRICT,
    CONSTRAINT assignment_submissions_status_check CHECK (status IN ('pending', 'passed', 'failed')),
    CONSTRAINT assignment_submissions_revision_count_check CHECK (revision_count BETWEEN 1 AND 20),
    CONSTRAINT assignment_submissions_timeline_check CHECK (updated_at >= submitted_at)
);

CREATE INDEX idx_assignment_submissions_assignment_status
    ON academy.assignment_submissions (assignment_id, status, updated_at DESC, id);

CREATE INDEX idx_assignment_submissions_enrollment
    ON academy.assignment_submissions (enrollment_id, updated_at DESC, id);

CREATE TABLE academy.assignment_submission_revisions (
    id UUID PRIMARY KEY,
    submission_id UUID NOT NULL,
    revision_number INTEGER NOT NULL,
    repository_url TEXT NOT NULL,
    comment TEXT NOT NULL,
    submitted_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT assignment_submission_revisions_id_submission_key UNIQUE (id, submission_id),
    CONSTRAINT assignment_submission_revisions_submission_number_key UNIQUE (submission_id, revision_number),
    CONSTRAINT assignment_submission_revisions_submission_fk
        FOREIGN KEY (submission_id) REFERENCES academy.assignment_submissions (id) ON DELETE RESTRICT,
    CONSTRAINT assignment_submission_revisions_number_check CHECK (revision_number BETWEEN 1 AND 20),
    CONSTRAINT assignment_submission_revisions_repository_check
        CHECK (
            repository_url = ''
            OR (
                CHAR_LENGTH(repository_url) BETWEEN 9 AND 2048
                AND repository_url ~ '^https://[^[:space:]]+$'
                AND repository_url !~ '^https://[^/]*@'
                AND STRPOS(repository_url, '#') = 0
            )
        ),
    CONSTRAINT assignment_submission_revisions_comment_check
        CHECK (comment = BTRIM(comment) AND CHAR_LENGTH(comment) <= 4000)
);

CREATE TABLE academy.assignment_submission_files (
    id UUID PRIMARY KEY,
    revision_id UUID NOT NULL,
    position INTEGER NOT NULL,
    object_key TEXT NOT NULL,
    filename TEXT NOT NULL,
    content_type TEXT NOT NULL,
    size_bytes BIGINT NOT NULL,
    sha256 TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT assignment_submission_files_revision_position_key UNIQUE (revision_id, position),
    CONSTRAINT assignment_submission_files_revision_object_key UNIQUE (revision_id, object_key),
    CONSTRAINT assignment_submission_files_revision_fk
        FOREIGN KEY (revision_id) REFERENCES academy.assignment_submission_revisions (id) ON DELETE RESTRICT,
    CONSTRAINT assignment_submission_files_position_check CHECK (position BETWEEN 1 AND 10),
    CONSTRAINT assignment_submission_files_object_key_check
        CHECK (
            object_key = BTRIM(object_key)
            AND CHAR_LENGTH(object_key) BETWEEN 1 AND 512
            AND object_key !~ '(^/|\\\\|(^|/)\.\.(/|$)|[[:cntrl:]])'
        ),
    CONSTRAINT assignment_submission_files_filename_check
        CHECK (
            filename = BTRIM(filename)
            AND CHAR_LENGTH(filename) BETWEEN 1 AND 255
            AND filename !~ '[/\\\\[:cntrl:]]'
            AND filename NOT IN ('.', '..')
        ),
    CONSTRAINT assignment_submission_files_content_type_check
        CHECK (content_type = LOWER(BTRIM(content_type)) AND CHAR_LENGTH(content_type) BETWEEN 3 AND 100),
    CONSTRAINT assignment_submission_files_size_check CHECK (size_bytes BETWEEN 1 AND 52428800),
    CONSTRAINT assignment_submission_files_sha256_check CHECK (sha256 ~ '^[0-9a-f]{64}$')
);

CREATE TABLE academy.assignment_grades (
    id UUID PRIMARY KEY,
    submission_id UUID NOT NULL,
    revision_id UUID NOT NULL,
    grader_user_id UUID NOT NULL,
    score INTEGER NOT NULL,
    outcome TEXT NOT NULL,
    feedback TEXT NOT NULL,
    supersedes_grade_id UUID,
    graded_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT assignment_grades_id_submission_key UNIQUE (id, submission_id),
    CONSTRAINT assignment_grades_submission_fk
        FOREIGN KEY (submission_id) REFERENCES academy.assignment_submissions (id) ON DELETE RESTRICT,
    CONSTRAINT assignment_grades_revision_submission_fk
        FOREIGN KEY (revision_id, submission_id)
        REFERENCES academy.assignment_submission_revisions (id, submission_id) ON DELETE RESTRICT,
    CONSTRAINT assignment_grades_supersedes_fk
        FOREIGN KEY (supersedes_grade_id) REFERENCES academy.assignment_grades (id) ON DELETE RESTRICT,
    CONSTRAINT assignment_grades_supersedes_check CHECK (supersedes_grade_id IS NULL OR supersedes_grade_id <> id),
    CONSTRAINT assignment_grades_score_check CHECK (score BETWEEN 0 AND 1000),
    CONSTRAINT assignment_grades_outcome_check CHECK (outcome IN ('passed', 'failed')),
    CONSTRAINT assignment_grades_feedback_check
        CHECK (feedback = BTRIM(feedback) AND CHAR_LENGTH(feedback) BETWEEN 1 AND 4000)
);

ALTER TABLE academy.assignment_submissions
    ADD CONSTRAINT assignment_submissions_current_revision_fk
        FOREIGN KEY (current_revision_id, id)
        REFERENCES academy.assignment_submission_revisions (id, submission_id)
        ON DELETE RESTRICT DEFERRABLE INITIALLY DEFERRED,
    ADD CONSTRAINT assignment_submissions_current_grade_fk
        FOREIGN KEY (current_grade_id, id)
        REFERENCES academy.assignment_grades (id, submission_id)
        ON DELETE RESTRICT DEFERRABLE INITIALLY DEFERRED;

CREATE FUNCTION academy.enforce_assignment_scope()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
        FROM academy.courses AS course
        JOIN academy.cohorts AS cohort ON cohort.id = course.cohort_id
        JOIN academy.curriculum_weeks AS week
          ON week.id = NEW.curriculum_week_id
         AND week.curriculum_version_id = NEW.curriculum_version_id
        WHERE course.id = NEW.course_id
          AND course.status = 'published'
          AND course.published_curriculum_version_id = NEW.curriculum_version_id
          AND NEW.opens_at >= cohort.starts_at
          AND NEW.due_at <= cohort.ends_at
    ) THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514', CONSTRAINT = 'assignments_scope_check',
            MESSAGE = 'assignments require the exact published curriculum week and a window inside the cohort';
    END IF;
    RETURN NULL;
END;
$$;

CREATE CONSTRAINT TRIGGER assignments_scope_check
    AFTER INSERT OR UPDATE ON academy.assignments
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION academy.enforce_assignment_scope();

CREATE FUNCTION academy.enforce_assignment_update()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    IF NEW.id <> OLD.id
       OR NEW.course_id <> OLD.course_id
       OR NEW.curriculum_version_id <> OLD.curriculum_version_id
       OR NEW.curriculum_week_id <> OLD.curriculum_week_id
       OR NEW.position <> OLD.position
       OR NEW.created_by_user_id <> OLD.created_by_user_id
       OR NEW.created_at <> OLD.created_at
       OR NEW.updated_at <= OLD.updated_at
       OR NEW.updated_at >= OLD.opens_at
       OR EXISTS (
           SELECT 1 FROM academy.assignment_submissions
           WHERE assignment_id = OLD.id
       ) THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514', CONSTRAINT = 'assignments_update_check',
            MESSAGE = 'assignment identity is immutable and definitions may change only before opening and before submissions';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER assignments_update_check
    BEFORE UPDATE ON academy.assignments
    FOR EACH ROW EXECUTE FUNCTION academy.enforce_assignment_update();

CREATE FUNCTION academy.enforce_assignment_revision()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
DECLARE
    file_count INTEGER;
BEGIN
    SELECT COUNT(*) INTO file_count
    FROM academy.assignment_submission_files
    WHERE revision_id = NEW.current_revision_id;

    IF NOT EXISTS (
        SELECT 1
        FROM academy.assignment_submission_revisions AS revision
        JOIN academy.assignments AS assignment ON assignment.id = NEW.assignment_id
        JOIN academy.enrollments AS enrollment
          ON enrollment.id = NEW.enrollment_id
         AND enrollment.course_id = NEW.course_id
         AND enrollment.user_id = NEW.user_id
        WHERE revision.id = NEW.current_revision_id
          AND revision.submission_id = NEW.id
          AND revision.revision_number = NEW.revision_count
          AND enrollment.status = 'active'
          AND enrollment.activated_at IS NOT NULL
          AND enrollment.activated_at <= revision.submitted_at
          AND revision.submitted_at >= assignment.opens_at
          AND revision.submitted_at < assignment.due_at
          AND (NOT assignment.repository_required OR revision.repository_url <> '')
          AND (assignment.files_allowed OR file_count = 0)
          AND file_count <= assignment.maximum_files
          AND (revision.repository_url <> '' OR file_count > 0)
          AND NOT EXISTS (
              SELECT 1
              FROM academy.assignment_submission_files AS owned_file
              WHERE owned_file.revision_id = NEW.current_revision_id
                AND owned_file.object_key NOT LIKE
                    'assignments/' || NEW.user_id::text || '/%'
          )
    ) THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514', CONSTRAINT = 'assignment_submissions_revision_scope_check',
            MESSAGE = 'the current assignment revision must satisfy enrollment, window, and artifact policy';
    END IF;

    IF NEW.current_grade_id IS NULL THEN
        IF NEW.status <> 'pending' THEN
            RAISE EXCEPTION USING
                ERRCODE = '23514', CONSTRAINT = 'assignment_submissions_grade_state_check',
                MESSAGE = 'an ungraded submission must remain pending';
        END IF;
    ELSIF NOT EXISTS (
        SELECT 1
        FROM academy.assignment_grades AS grade
        WHERE grade.id = NEW.current_grade_id
          AND grade.submission_id = NEW.id
          AND grade.revision_id = NEW.current_revision_id
          AND grade.outcome = NEW.status
    ) THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514', CONSTRAINT = 'assignment_submissions_grade_state_check',
            MESSAGE = 'the current grade must target the current revision and determine submission status';
    END IF;
    RETURN NULL;
END;
$$;

CREATE CONSTRAINT TRIGGER assignment_submissions_revision_scope_check
    AFTER INSERT OR UPDATE ON academy.assignment_submissions
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW EXECUTE FUNCTION academy.enforce_assignment_revision();

CREATE FUNCTION academy.enforce_assignment_submission_update()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    IF NEW.id <> OLD.id
       OR NEW.assignment_id <> OLD.assignment_id
       OR NEW.enrollment_id <> OLD.enrollment_id
       OR NEW.course_id <> OLD.course_id
       OR NEW.user_id <> OLD.user_id
       OR NEW.submitted_at <> OLD.submitted_at
       OR NEW.updated_at <= OLD.updated_at THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514', CONSTRAINT = 'assignment_submissions_update_check',
            MESSAGE = 'submission identity is immutable and update time must advance';
    END IF;

    IF NEW.current_revision_id <> OLD.current_revision_id THEN
        IF OLD.status = 'passed'
           OR NEW.current_grade_id IS NOT NULL
           OR NEW.status <> 'pending'
           OR NEW.revision_count <> OLD.revision_count + 1 THEN
            RAISE EXCEPTION USING
                ERRCODE = '23514', CONSTRAINT = 'assignment_submissions_resubmission_check',
                MESSAGE = 'resubmission must append one revision, clear grading, and cannot replace passed work';
        END IF;
    ELSIF NEW.current_grade_id IS DISTINCT FROM OLD.current_grade_id THEN
        IF NEW.revision_count <> OLD.revision_count OR NEW.current_grade_id IS NULL THEN
            RAISE EXCEPTION USING
                ERRCODE = '23514', CONSTRAINT = 'assignment_submissions_grading_check',
                MESSAGE = 'grading must retain the current revision and set a current grade';
        END IF;
    ELSE
        RAISE EXCEPTION USING
            ERRCODE = '23514', CONSTRAINT = 'assignment_submissions_update_reason_check',
            MESSAGE = 'submission updates require a new revision or grade';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER assignment_submissions_update_check
    BEFORE UPDATE ON academy.assignment_submissions
    FOR EACH ROW EXECUTE FUNCTION academy.enforce_assignment_submission_update();

CREATE FUNCTION academy.enforce_assignment_grade()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
DECLARE
    required_outcome TEXT;
BEGIN
    SELECT CASE WHEN NEW.score >= assignment.passing_score THEN 'passed' ELSE 'failed' END
      INTO required_outcome
    FROM academy.assignment_submissions AS submission
    JOIN academy.assignments AS assignment ON assignment.id = submission.assignment_id
    WHERE submission.id = NEW.submission_id
      AND NEW.score <= assignment.maximum_score;

    IF NOT EXISTS (
        SELECT 1
        FROM academy.assignment_submissions AS submission
        WHERE submission.id = NEW.submission_id
          AND submission.current_revision_id = NEW.revision_id
          AND submission.current_grade_id IS NOT DISTINCT FROM NEW.supersedes_grade_id
    ) THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514', CONSTRAINT = 'assignment_grades_current_state_check',
            MESSAGE = 'a grade must target the current revision and supersede the current grade';
    END IF;

    IF required_outcome IS NULL OR NEW.outcome <> required_outcome THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514', CONSTRAINT = 'assignment_grades_score_outcome_check',
            MESSAGE = 'grade score must fit the assignment and determine the outcome';
    END IF;

    IF NEW.supersedes_grade_id IS NULL THEN
        IF EXISTS (
            SELECT 1 FROM academy.assignment_grades
            WHERE submission_id = NEW.submission_id AND revision_id = NEW.revision_id
        ) THEN
            RAISE EXCEPTION USING
                ERRCODE = '23514', CONSTRAINT = 'assignment_grades_supersession_check',
                MESSAGE = 'a repeated grade must supersede the current grade';
        END IF;
    ELSIF NOT EXISTS (
        SELECT 1 FROM academy.assignment_grades AS previous
        WHERE previous.id = NEW.supersedes_grade_id
          AND previous.submission_id = NEW.submission_id
          AND previous.revision_id = NEW.revision_id
          AND previous.graded_at < NEW.graded_at
    ) THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514', CONSTRAINT = 'assignment_grades_supersession_check',
            MESSAGE = 'a correction must supersede the current grade for the same revision';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER assignment_grades_score_outcome_check
    BEFORE INSERT ON academy.assignment_grades
    FOR EACH ROW EXECUTE FUNCTION academy.enforce_assignment_grade();

CREATE FUNCTION academy.prevent_assignment_history_mutation()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    RAISE EXCEPTION USING
        ERRCODE = '23514', CONSTRAINT = 'assignment_history_immutable_check',
        MESSAGE = 'assignment submission history is immutable';
END;
$$;

CREATE TRIGGER assignments_delete_check
    BEFORE DELETE ON academy.assignments
    FOR EACH ROW EXECUTE FUNCTION academy.prevent_assignment_history_mutation();
CREATE TRIGGER assignment_submissions_delete_check
    BEFORE DELETE ON academy.assignment_submissions
    FOR EACH ROW EXECUTE FUNCTION academy.prevent_assignment_history_mutation();
CREATE TRIGGER assignment_submission_revisions_immutable_check
    BEFORE UPDATE OR DELETE ON academy.assignment_submission_revisions
    FOR EACH ROW EXECUTE FUNCTION academy.prevent_assignment_history_mutation();
CREATE TRIGGER assignment_submission_files_immutable_check
    BEFORE UPDATE OR DELETE ON academy.assignment_submission_files
    FOR EACH ROW EXECUTE FUNCTION academy.prevent_assignment_history_mutation();
CREATE TRIGGER assignment_grades_immutable_check
    BEFORE UPDATE OR DELETE ON academy.assignment_grades
    FOR EACH ROW EXECUTE FUNCTION academy.prevent_assignment_history_mutation();

COMMIT;
