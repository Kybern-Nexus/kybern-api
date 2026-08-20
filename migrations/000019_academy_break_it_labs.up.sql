BEGIN;

CREATE TABLE academy.break_it_labs (
    id UUID PRIMARY KEY,
    course_id UUID NOT NULL REFERENCES academy.courses (id) ON DELETE RESTRICT,
    title TEXT NOT NULL,
    scenario TEXT NOT NULL,
    broken_artifact TEXT NOT NULL,
    official_solution TEXT NOT NULL,
    opens_at TIMESTAMPTZ NOT NULL,
    closes_at TIMESTAMPTZ NOT NULL,
    status TEXT NOT NULL,
    created_by_user_id UUID NOT NULL,
    published_by_user_id UUID,
    published_at TIMESTAMPTZ,
    archived_by_user_id UUID,
    archived_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT break_it_labs_id_course_key UNIQUE (id, course_id),
    CONSTRAINT break_it_labs_title_check CHECK (title = BTRIM(title) AND CHAR_LENGTH(title) BETWEEN 1 AND 200),
    CONSTRAINT break_it_labs_scenario_check CHECK (scenario = BTRIM(scenario) AND CHAR_LENGTH(scenario) BETWEEN 1 AND 30000),
    CONSTRAINT break_it_labs_broken_check CHECK (broken_artifact = BTRIM(broken_artifact) AND CHAR_LENGTH(broken_artifact) BETWEEN 1 AND 100000),
    CONSTRAINT break_it_labs_solution_check CHECK (official_solution = BTRIM(official_solution) AND CHAR_LENGTH(official_solution) BETWEEN 1 AND 100000),
    CONSTRAINT break_it_labs_window_check CHECK (closes_at > opens_at),
    CONSTRAINT break_it_labs_status_check CHECK (status IN ('draft', 'published', 'archived')),
    CONSTRAINT break_it_labs_timeline_check CHECK (
        created_at <= updated_at
        AND (status = 'draft' OR published_at IS NOT NULL)
        AND ((published_at IS NULL AND published_by_user_id IS NULL) OR (published_at BETWEEN created_at AND updated_at AND published_by_user_id IS NOT NULL))
        AND (
            (status <> 'archived' AND archived_at IS NULL AND archived_by_user_id IS NULL)
            OR
            (status = 'archived' AND archived_at BETWEEN published_at AND updated_at AND archived_by_user_id IS NOT NULL)
        )
    )
);

CREATE INDEX idx_break_it_labs_course_window ON academy.break_it_labs (course_id, opens_at, closes_at, id);
CREATE INDEX idx_break_it_labs_public ON academy.break_it_labs (closes_at DESC, id) WHERE status IN ('published', 'archived');

CREATE TABLE academy.lab_submissions (
    id UUID PRIMARY KEY,
    lab_id UUID NOT NULL,
    enrollment_id UUID NOT NULL,
    course_id UUID NOT NULL,
    user_id UUID NOT NULL,
    current_revision_id UUID NOT NULL,
    current_review_id UUID,
    status TEXT NOT NULL,
    revision_count INTEGER NOT NULL,
    submitted_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT lab_submissions_id_lab_key UNIQUE (id, lab_id),
    CONSTRAINT lab_submissions_lab_enrollment_key UNIQUE (lab_id, enrollment_id),
    CONSTRAINT lab_submissions_lab_user_key UNIQUE (lab_id, user_id),
    CONSTRAINT lab_submissions_lab_course_fk FOREIGN KEY (lab_id, course_id) REFERENCES academy.break_it_labs (id, course_id) ON DELETE RESTRICT,
    CONSTRAINT lab_submissions_enrollment_scope_fk FOREIGN KEY (enrollment_id, course_id, user_id) REFERENCES academy.enrollments (id, course_id, user_id) ON DELETE RESTRICT,
    CONSTRAINT lab_submissions_status_check CHECK (status IN ('pending', 'changes_requested', 'accepted')),
    CONSTRAINT lab_submissions_revision_count_check CHECK (revision_count BETWEEN 1 AND 20),
    CONSTRAINT lab_submissions_timeline_check CHECK (updated_at >= submitted_at)
);

CREATE INDEX idx_lab_submissions_lab_status ON academy.lab_submissions (lab_id, status, updated_at DESC, id);

CREATE TABLE academy.lab_submission_revisions (
    id UUID PRIMARY KEY,
    submission_id UUID NOT NULL REFERENCES academy.lab_submissions (id) ON DELETE RESTRICT,
    revision_number INTEGER NOT NULL,
    proposed_fix TEXT NOT NULL,
    submitted_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT lab_submission_revisions_id_submission_key UNIQUE (id, submission_id),
    CONSTRAINT lab_submission_revisions_submission_number_key UNIQUE (submission_id, revision_number),
    CONSTRAINT lab_submission_revisions_number_check CHECK (revision_number BETWEEN 1 AND 20),
    CONSTRAINT lab_submission_revisions_fix_check CHECK (proposed_fix = BTRIM(proposed_fix) AND CHAR_LENGTH(proposed_fix) BETWEEN 1 AND 100000)
);

CREATE TABLE academy.lab_submission_reviews (
    id UUID PRIMARY KEY,
    submission_id UUID NOT NULL,
    revision_id UUID NOT NULL,
    reviewer_user_id UUID NOT NULL,
    decision TEXT NOT NULL,
    feedback TEXT NOT NULL,
    supersedes_review_id UUID,
    reviewed_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT lab_submission_reviews_id_submission_key UNIQUE (id, submission_id),
    CONSTRAINT lab_submission_reviews_submission_fk FOREIGN KEY (submission_id) REFERENCES academy.lab_submissions (id) ON DELETE RESTRICT,
    CONSTRAINT lab_submission_reviews_revision_submission_fk FOREIGN KEY (revision_id, submission_id) REFERENCES academy.lab_submission_revisions (id, submission_id) ON DELETE RESTRICT,
    CONSTRAINT lab_submission_reviews_supersedes_fk FOREIGN KEY (supersedes_review_id) REFERENCES academy.lab_submission_reviews (id) ON DELETE RESTRICT,
    CONSTRAINT lab_submission_reviews_decision_check CHECK (decision IN ('changes_requested', 'accepted')),
    CONSTRAINT lab_submission_reviews_feedback_check CHECK (feedback = BTRIM(feedback) AND CHAR_LENGTH(feedback) BETWEEN 1 AND 4000),
    CONSTRAINT lab_submission_reviews_supersedes_check CHECK (supersedes_review_id IS NULL OR supersedes_review_id <> id)
);

CREATE TABLE academy.lab_winners (
    id UUID PRIMARY KEY,
    lab_id UUID NOT NULL,
    submission_id UUID NOT NULL,
    review_id UUID NOT NULL,
    selected_by_user_id UUID NOT NULL,
    citation TEXT NOT NULL,
    selected_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT lab_winners_submission_key UNIQUE (submission_id),
    CONSTRAINT lab_winners_lab_submission_fk FOREIGN KEY (submission_id, lab_id) REFERENCES academy.lab_submissions (id, lab_id) ON DELETE RESTRICT,
    CONSTRAINT lab_winners_review_submission_fk FOREIGN KEY (review_id, submission_id) REFERENCES academy.lab_submission_reviews (id, submission_id) ON DELETE RESTRICT,
    CONSTRAINT lab_winners_citation_check CHECK (citation = BTRIM(citation) AND CHAR_LENGTH(citation) BETWEEN 1 AND 500)
);

ALTER TABLE academy.lab_submissions
    ADD CONSTRAINT lab_submissions_current_revision_fk FOREIGN KEY (current_revision_id, id) REFERENCES academy.lab_submission_revisions (id, submission_id) ON DELETE RESTRICT DEFERRABLE INITIALLY DEFERRED,
    ADD CONSTRAINT lab_submissions_current_review_fk FOREIGN KEY (current_review_id, id) REFERENCES academy.lab_submission_reviews (id, submission_id) ON DELETE RESTRICT DEFERRABLE INITIALLY DEFERRED;

CREATE FUNCTION academy.enforce_break_it_lab_scope() RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM academy.courses course
        JOIN academy.cohorts cohort ON cohort.id = course.cohort_id
        WHERE course.id = NEW.course_id
          AND course.status = 'published'
          AND NEW.opens_at >= cohort.starts_at
          AND NEW.closes_at <= cohort.ends_at
    ) THEN
        RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'break_it_labs_scope_check', MESSAGE = 'labs require a published course and a window inside its cohort';
    END IF;
    RETURN NULL;
END;
$$;

CREATE CONSTRAINT TRIGGER break_it_labs_scope_check AFTER INSERT OR UPDATE OF course_id, opens_at, closes_at ON academy.break_it_labs DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION academy.enforce_break_it_lab_scope();

CREATE FUNCTION academy.enforce_break_it_lab_update() RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.id <> OLD.id OR NEW.course_id <> OLD.course_id OR NEW.created_by_user_id <> OLD.created_by_user_id OR NEW.created_at <> OLD.created_at OR NEW.updated_at <= OLD.updated_at THEN
        RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'break_it_labs_update_check', MESSAGE = 'lab identity is immutable and update time must advance';
    END IF;
    IF OLD.status <> 'draft' AND (
        NEW.title <> OLD.title OR NEW.scenario <> OLD.scenario OR NEW.broken_artifact <> OLD.broken_artifact OR
        NEW.official_solution <> OLD.official_solution OR NEW.opens_at <> OLD.opens_at OR NEW.closes_at <> OLD.closes_at
    ) THEN
        RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'break_it_labs_published_content_check', MESSAGE = 'published lab content is immutable';
    END IF;
    IF NOT ((OLD.status = 'draft' AND NEW.status IN ('draft','published')) OR (OLD.status = 'published' AND NEW.status IN ('published','archived')) OR (OLD.status = 'archived' AND NEW.status = 'archived')) THEN
        RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'break_it_labs_status_transition_check', MESSAGE = 'invalid lab status transition';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER break_it_labs_update_check BEFORE UPDATE ON academy.break_it_labs FOR EACH ROW EXECUTE FUNCTION academy.enforce_break_it_lab_update();

CREATE FUNCTION academy.enforce_lab_submission_state() RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM academy.lab_submission_revisions revision
        JOIN academy.break_it_labs lab ON lab.id = NEW.lab_id
        JOIN academy.enrollments enrollment ON enrollment.id = NEW.enrollment_id AND enrollment.course_id = NEW.course_id AND enrollment.user_id = NEW.user_id
        WHERE revision.id = NEW.current_revision_id AND revision.submission_id = NEW.id AND revision.revision_number = NEW.revision_count
          AND lab.course_id = NEW.course_id AND lab.status = 'published'
          AND enrollment.status = 'active' AND enrollment.activated_at IS NOT NULL AND enrollment.activated_at <= revision.submitted_at
          AND revision.submitted_at >= lab.opens_at AND revision.submitted_at < lab.closes_at
    ) THEN
        RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'lab_submissions_scope_check', MESSAGE = 'submission requires an active exact-course enrollment inside the open lab window';
    END IF;
    RETURN NULL;
END;
$$;

CREATE CONSTRAINT TRIGGER lab_submissions_scope_check AFTER INSERT OR UPDATE OF current_revision_id, revision_count ON academy.lab_submissions DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION academy.enforce_lab_submission_state();

CREATE FUNCTION academy.enforce_lab_submission_review_state() RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.current_review_id IS NULL THEN
        IF NEW.status <> 'pending' THEN
            RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'lab_submissions_review_state_check', MESSAGE = 'an unreviewed submission must remain pending';
        END IF;
    ELSIF NOT EXISTS (
        SELECT 1 FROM academy.lab_submission_reviews review
        WHERE review.id = NEW.current_review_id AND review.submission_id = NEW.id AND review.revision_id = NEW.current_revision_id AND review.decision = NEW.status
    ) THEN
        RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'lab_submissions_review_state_check', MESSAGE = 'current review must target the current revision and determine status';
    END IF;
    RETURN NULL;
END;
$$;

CREATE CONSTRAINT TRIGGER lab_submissions_review_state_check AFTER INSERT OR UPDATE OF current_review_id, status ON academy.lab_submissions DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION academy.enforce_lab_submission_review_state();

CREATE FUNCTION academy.enforce_lab_submission_update() RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.id <> OLD.id OR NEW.lab_id <> OLD.lab_id OR NEW.enrollment_id <> OLD.enrollment_id OR NEW.course_id <> OLD.course_id OR NEW.user_id <> OLD.user_id OR NEW.submitted_at <> OLD.submitted_at OR NEW.updated_at <= OLD.updated_at THEN
        RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'lab_submissions_update_check', MESSAGE = 'submission identity is immutable and update time must advance';
    END IF;
    IF NEW.current_revision_id <> OLD.current_revision_id THEN
        IF OLD.status = 'accepted' OR NEW.current_review_id IS NOT NULL OR NEW.status <> 'pending' OR NEW.revision_count <> OLD.revision_count + 1 THEN
            RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'lab_submissions_resubmission_check', MESSAGE = 'resubmission must append one revision, clear review, and cannot replace accepted work';
        END IF;
    ELSIF NEW.current_review_id IS DISTINCT FROM OLD.current_review_id THEN
        IF NEW.revision_count <> OLD.revision_count OR NEW.current_review_id IS NULL THEN
            RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'lab_submissions_review_update_check', MESSAGE = 'reviewing must retain the current revision and set a review';
        END IF;
    ELSE
        RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'lab_submissions_update_reason_check', MESSAGE = 'submission updates require a new revision or review';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER lab_submissions_update_check BEFORE UPDATE ON academy.lab_submissions FOR EACH ROW EXECUTE FUNCTION academy.enforce_lab_submission_update();

CREATE FUNCTION academy.enforce_lab_review() RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM academy.lab_submissions submission
        WHERE submission.id = NEW.submission_id AND submission.current_revision_id = NEW.revision_id AND submission.current_review_id IS NOT DISTINCT FROM NEW.supersedes_review_id
    ) THEN
        RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'lab_submission_reviews_current_state_check', MESSAGE = 'review must target current submission state';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER lab_submission_reviews_current_state_check BEFORE INSERT ON academy.lab_submission_reviews FOR EACH ROW EXECUTE FUNCTION academy.enforce_lab_review();

CREATE FUNCTION academy.enforce_lab_winner() RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM academy.lab_submissions submission
        JOIN academy.break_it_labs lab ON lab.id = submission.lab_id
        JOIN academy.lab_submission_reviews review ON review.id = submission.current_review_id
        WHERE submission.id = NEW.submission_id AND submission.lab_id = NEW.lab_id
          AND submission.status = 'accepted' AND review.id = NEW.review_id AND review.revision_id = submission.current_revision_id
          AND lab.status IN ('published','archived') AND NEW.selected_at >= lab.closes_at
    ) THEN
        RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'lab_winners_accepted_closed_check', MESSAGE = 'winner requires accepted current work after lab close';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER lab_winners_accepted_closed_check BEFORE INSERT ON academy.lab_winners FOR EACH ROW EXECUTE FUNCTION academy.enforce_lab_winner();

CREATE FUNCTION academy.prevent_lab_history_mutation() RETURNS TRIGGER LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION USING ERRCODE = '23514', CONSTRAINT = 'lab_history_immutable_check', MESSAGE = 'lab history is immutable';
END;
$$;

CREATE TRIGGER break_it_labs_delete_check BEFORE DELETE ON academy.break_it_labs FOR EACH ROW EXECUTE FUNCTION academy.prevent_lab_history_mutation();
CREATE TRIGGER lab_submissions_delete_check BEFORE DELETE ON academy.lab_submissions FOR EACH ROW EXECUTE FUNCTION academy.prevent_lab_history_mutation();
CREATE TRIGGER lab_submission_revisions_immutable_check BEFORE UPDATE OR DELETE ON academy.lab_submission_revisions FOR EACH ROW EXECUTE FUNCTION academy.prevent_lab_history_mutation();
CREATE TRIGGER lab_submission_reviews_immutable_check BEFORE UPDATE OR DELETE ON academy.lab_submission_reviews FOR EACH ROW EXECUTE FUNCTION academy.prevent_lab_history_mutation();
CREATE TRIGGER lab_winners_immutable_check BEFORE UPDATE OR DELETE ON academy.lab_winners FOR EACH ROW EXECUTE FUNCTION academy.prevent_lab_history_mutation();

COMMIT;
