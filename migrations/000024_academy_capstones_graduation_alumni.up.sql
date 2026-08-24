BEGIN;

INSERT INTO auth.permissions (id, permission_key, name, description, created_at, updated_at)
VALUES (
    '00000000-0000-4000-8000-000000000024'::uuid,
    'academy.graduation.manage',
    'Manage Academy graduation',
    'Reviews capstones, approves enrollment graduation, and manages alumni publication.',
    TIMESTAMPTZ '2026-08-24 00:00:00+00',
    TIMESTAMPTZ '2026-08-24 00:00:00+00'
);

ALTER TABLE academy.notifications
    DROP CONSTRAINT notifications_kind_check,
    DROP CONSTRAINT notifications_subject_type_check;
ALTER TABLE academy.notifications
    ADD CONSTRAINT notifications_kind_check CHECK (kind IN (
        'enrollment_activated','instructor_assigned','curriculum_reviewed',
        'session_scheduled','session_rescheduled','session_cancelled','recording_published',
        'assignment_created','assignment_graded','lab_published','lab_reviewed','lab_winner',
        'discussion_reply','discussion_mention','discussion_reaction','discussion_endorsement',
        'capstone_reviewed','graduation_approved'
    )),
    ADD CONSTRAINT notifications_subject_type_check CHECK (subject_type IN (
        'enrollment','course','curriculum_version','session','assignment','assignment_submission',
        'lab','lab_submission','discussion_thread','capstone','graduation'
    ));

CREATE TABLE academy.capstones (
    id UUID PRIMARY KEY,
    enrollment_id UUID NOT NULL,
    cohort_id UUID NOT NULL,
    course_id UUID NOT NULL,
    user_id UUID NOT NULL,
    title TEXT NOT NULL,
    description TEXT NOT NULL,
    architecture_diagram_url TEXT NOT NULL DEFAULT '',
    live_demo_url TEXT NOT NULL DEFAULT '',
    repository_url TEXT NOT NULL,
    linkedin_url TEXT NOT NULL DEFAULT '',
    github_url TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL,
    revision_count INTEGER NOT NULL DEFAULT 0,
    current_revision_id UUID,
    submitted_at TIMESTAMPTZ,
    reviewed_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT capstones_enrollment_key UNIQUE (enrollment_id),
    CONSTRAINT capstones_id_enrollment_key UNIQUE (id, enrollment_id),
    CONSTRAINT capstones_enrollment_scope_fk
        FOREIGN KEY (enrollment_id, cohort_id, course_id, user_id)
        REFERENCES academy.enrollments (id, cohort_id, course_id, user_id) ON DELETE RESTRICT,
    CONSTRAINT capstones_status_check CHECK (status IN ('draft', 'submitted', 'changes_requested', 'approved')),
    CONSTRAINT capstones_revision_count_check CHECK (revision_count BETWEEN 0 AND 20),
    CONSTRAINT capstones_content_check CHECK (
        title = BTRIM(title) AND CHAR_LENGTH(title) BETWEEN 1 AND 200
        AND description = BTRIM(description) AND CHAR_LENGTH(description) BETWEEN 1 AND 10000
        AND repository_url ~ '^https://[^[:space:]]+$' AND repository_url !~ '^https://[^/]*@' AND STRPOS(repository_url, '#') = 0
        AND (architecture_diagram_url = '' OR (architecture_diagram_url ~ '^https://[^[:space:]]+$' AND architecture_diagram_url !~ '^https://[^/]*@' AND STRPOS(architecture_diagram_url, '#') = 0))
        AND (live_demo_url = '' OR (live_demo_url ~ '^https://[^[:space:]]+$' AND live_demo_url !~ '^https://[^/]*@' AND STRPOS(live_demo_url, '#') = 0))
        AND (linkedin_url = '' OR (linkedin_url ~ '^https://[^[:space:]]+$' AND linkedin_url !~ '^https://[^/]*@' AND STRPOS(linkedin_url, '#') = 0))
        AND (github_url = '' OR (github_url ~ '^https://[^[:space:]]+$' AND github_url !~ '^https://[^/]*@' AND STRPOS(github_url, '#') = 0))
    ),
    CONSTRAINT capstones_lifecycle_check CHECK (
        updated_at >= created_at
        AND (submitted_at IS NULL OR submitted_at BETWEEN created_at AND updated_at)
        AND (reviewed_at IS NULL OR reviewed_at BETWEEN created_at AND updated_at)
        AND (
            (status = 'draft' AND revision_count = 0 AND current_revision_id IS NULL AND submitted_at IS NULL AND reviewed_at IS NULL)
            OR (status = 'submitted' AND revision_count > 0 AND current_revision_id IS NOT NULL AND submitted_at IS NOT NULL AND reviewed_at IS NULL)
            OR (status = 'changes_requested' AND revision_count > 0 AND current_revision_id IS NOT NULL AND submitted_at IS NOT NULL AND reviewed_at IS NOT NULL)
            OR (status = 'approved' AND revision_count > 0 AND current_revision_id IS NOT NULL AND submitted_at IS NOT NULL AND reviewed_at IS NOT NULL)
        )
    )
);

CREATE INDEX idx_capstones_review_queue ON academy.capstones (status, submitted_at, id);
CREATE INDEX idx_capstones_user_history ON academy.capstones (user_id, created_at DESC, id);

CREATE TABLE academy.capstone_revisions (
    id UUID PRIMARY KEY,
    capstone_id UUID NOT NULL,
    revision_number INTEGER NOT NULL,
    title TEXT NOT NULL,
    description TEXT NOT NULL,
    architecture_diagram_url TEXT NOT NULL DEFAULT '',
    live_demo_url TEXT NOT NULL DEFAULT '',
    repository_url TEXT NOT NULL,
    linkedin_url TEXT NOT NULL DEFAULT '',
    github_url TEXT NOT NULL DEFAULT '',
    submitted_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT capstone_revisions_id_capstone_key UNIQUE (id, capstone_id),
    CONSTRAINT capstone_revisions_capstone_number_key UNIQUE (capstone_id, revision_number),
    CONSTRAINT capstone_revisions_capstone_fk FOREIGN KEY (capstone_id) REFERENCES academy.capstones (id) ON DELETE RESTRICT,
    CONSTRAINT capstone_revisions_number_check CHECK (revision_number BETWEEN 1 AND 20),
    CONSTRAINT capstone_revisions_content_check CHECK (
        title = BTRIM(title) AND CHAR_LENGTH(title) BETWEEN 1 AND 200
        AND description = BTRIM(description) AND CHAR_LENGTH(description) BETWEEN 1 AND 10000
        AND repository_url ~ '^https://[^[:space:]]+$' AND repository_url !~ '^https://[^/]*@' AND STRPOS(repository_url, '#') = 0
        AND (architecture_diagram_url = '' OR (architecture_diagram_url ~ '^https://[^[:space:]]+$' AND architecture_diagram_url !~ '^https://[^/]*@' AND STRPOS(architecture_diagram_url, '#') = 0))
        AND (live_demo_url = '' OR (live_demo_url ~ '^https://[^[:space:]]+$' AND live_demo_url !~ '^https://[^/]*@' AND STRPOS(live_demo_url, '#') = 0))
        AND (linkedin_url = '' OR (linkedin_url ~ '^https://[^[:space:]]+$' AND linkedin_url !~ '^https://[^/]*@' AND STRPOS(linkedin_url, '#') = 0))
        AND (github_url = '' OR (github_url ~ '^https://[^[:space:]]+$' AND github_url !~ '^https://[^/]*@' AND STRPOS(github_url, '#') = 0))
    )
);

ALTER TABLE academy.capstones ADD CONSTRAINT capstones_current_revision_fk
    FOREIGN KEY (current_revision_id, id) REFERENCES academy.capstone_revisions (id, capstone_id) DEFERRABLE INITIALLY DEFERRED;

CREATE TABLE academy.capstone_reviews (
    id UUID PRIMARY KEY,
    capstone_id UUID NOT NULL,
    revision_id UUID NOT NULL,
    reviewer_user_id UUID NOT NULL,
    decision TEXT NOT NULL,
    feedback TEXT NOT NULL,
    decided_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT capstone_reviews_revision_once_key UNIQUE (revision_id),
    CONSTRAINT capstone_reviews_revision_fk FOREIGN KEY (revision_id, capstone_id)
        REFERENCES academy.capstone_revisions (id, capstone_id) ON DELETE RESTRICT,
    CONSTRAINT capstone_reviews_decision_check CHECK (decision IN ('changes_requested', 'approved')),
    CONSTRAINT capstone_reviews_feedback_check CHECK (
        feedback = BTRIM(feedback) AND CHAR_LENGTH(feedback) <= 4000
        AND (decision <> 'changes_requested' OR CHAR_LENGTH(feedback) > 0)
    )
);

CREATE INDEX idx_capstone_reviews_capstone_history ON academy.capstone_reviews (capstone_id, decided_at, id);

CREATE FUNCTION academy.enforce_capstone_review_chronology() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE revision_submitted_at TIMESTAMPTZ;
BEGIN
    SELECT submitted_at INTO revision_submitted_at
    FROM academy.capstone_revisions
    WHERE id = NEW.revision_id AND capstone_id = NEW.capstone_id;
    IF revision_submitted_at IS NULL OR NEW.decided_at < revision_submitted_at THEN
        RAISE EXCEPTION 'capstone review cannot precede its submitted revision' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER capstone_reviews_chronology_check
BEFORE INSERT ON academy.capstone_reviews
FOR EACH ROW EXECUTE FUNCTION academy.enforce_capstone_review_chronology();

CREATE TABLE academy.graduations (
    id UUID PRIMARY KEY,
    capstone_id UUID NOT NULL UNIQUE,
    revision_id UUID NOT NULL UNIQUE,
    enrollment_id UUID NOT NULL UNIQUE,
    cohort_id UUID NOT NULL,
    course_id UUID NOT NULL,
    user_id UUID NOT NULL,
    approved_by_user_id UUID NOT NULL,
    approved_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT graduations_capstone_enrollment_fk FOREIGN KEY (capstone_id, enrollment_id)
        REFERENCES academy.capstones (id, enrollment_id) ON DELETE RESTRICT,
    CONSTRAINT graduations_revision_capstone_fk FOREIGN KEY (revision_id, capstone_id)
        REFERENCES academy.capstone_revisions (id, capstone_id) ON DELETE RESTRICT,
    CONSTRAINT graduations_enrollment_scope_fk FOREIGN KEY (enrollment_id, cohort_id, course_id, user_id)
        REFERENCES academy.enrollments (id, cohort_id, course_id, user_id) ON DELETE RESTRICT
);

CREATE FUNCTION academy.enforce_graduation_approval() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE review_decided_at TIMESTAMPTZ;
BEGIN
    SELECT decided_at INTO review_decided_at
    FROM academy.capstone_reviews
    WHERE capstone_id = NEW.capstone_id
      AND revision_id = NEW.revision_id
      AND decision = 'approved';
    IF review_decided_at IS NULL OR NEW.approved_at < review_decided_at THEN
        RAISE EXCEPTION 'graduation requires approval of the exact revision' USING ERRCODE = '23514';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER graduations_approval_check
BEFORE INSERT ON academy.graduations
FOR EACH ROW EXECUTE FUNCTION academy.enforce_graduation_approval();

CREATE TABLE academy.alumni_profiles (
    id UUID PRIMARY KEY,
    graduation_id UUID NOT NULL UNIQUE,
    enrollment_id UUID NOT NULL UNIQUE,
    cohort_id UUID NOT NULL,
    course_id UUID NOT NULL,
    user_id UUID NOT NULL,
    slug TEXT NOT NULL UNIQUE,
    display_name TEXT NOT NULL,
    cohort_name TEXT NOT NULL,
    course_name TEXT NOT NULL,
    capstone_title TEXT NOT NULL,
    capstone_description TEXT NOT NULL,
    architecture_diagram_url TEXT NOT NULL DEFAULT '',
    live_demo_url TEXT NOT NULL DEFAULT '',
    repository_url TEXT NOT NULL,
    linkedin_url TEXT NOT NULL DEFAULT '',
    github_url TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL,
    unpublished_reason TEXT NOT NULL DEFAULT '',
    unpublished_by_user_id UUID,
    unpublished_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT alumni_profiles_graduation_fk FOREIGN KEY (graduation_id) REFERENCES academy.graduations (id) ON DELETE RESTRICT,
    CONSTRAINT alumni_profiles_slug_check CHECK (slug ~ '^[a-z0-9]+(?:-[a-z0-9]+)*$' AND CHAR_LENGTH(slug) BETWEEN 10 AND 180),
    CONSTRAINT alumni_profiles_status_check CHECK (status IN ('published', 'unpublished')),
    CONSTRAINT alumni_profiles_public_content_check CHECK (
        display_name = BTRIM(display_name) AND CHAR_LENGTH(display_name) BETWEEN 1 AND 241
        AND cohort_name = BTRIM(cohort_name) AND CHAR_LENGTH(cohort_name) BETWEEN 1 AND 160
        AND course_name = BTRIM(course_name) AND CHAR_LENGTH(course_name) BETWEEN 1 AND 160
        AND capstone_title = BTRIM(capstone_title) AND CHAR_LENGTH(capstone_title) BETWEEN 1 AND 200
        AND capstone_description = BTRIM(capstone_description) AND CHAR_LENGTH(capstone_description) BETWEEN 1 AND 10000
    ),
    CONSTRAINT alumni_profiles_timeline_check CHECK (
        updated_at >= created_at AND (
            (status = 'published' AND unpublished_reason = '' AND unpublished_by_user_id IS NULL AND unpublished_at IS NULL)
            OR (status = 'unpublished' AND unpublished_reason = BTRIM(unpublished_reason) AND CHAR_LENGTH(unpublished_reason) BETWEEN 1 AND 500 AND unpublished_by_user_id IS NOT NULL AND unpublished_at BETWEEN created_at AND updated_at)
        )
    )
);

CREATE INDEX idx_alumni_profiles_public ON academy.alumni_profiles (created_at DESC, id) WHERE status = 'published';
CREATE INDEX idx_alumni_profiles_user ON academy.alumni_profiles (user_id, created_at DESC, id);

CREATE FUNCTION academy.prevent_alumni_profile_delete() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'alumni profiles are durable; set status to unpublished instead' USING ERRCODE = '23514';
END;
$$;

CREATE TRIGGER alumni_profiles_prevent_delete
BEFORE DELETE ON academy.alumni_profiles
FOR EACH ROW EXECUTE FUNCTION academy.prevent_alumni_profile_delete();

COMMIT;
