BEGIN;

CREATE TABLE academy.cohorts (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    code TEXT NOT NULL,
    name TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'draft',
    capacity INTEGER NOT NULL,
    applications_open_at TIMESTAMPTZ NOT NULL,
    applications_close_at TIMESTAMPTZ NOT NULL,
    starts_at TIMESTAMPTZ NOT NULL,
    ends_at TIMESTAMPTZ NOT NULL,
    status_changed_at TIMESTAMPTZ NOT NULL,
    completed_at TIMESTAMPTZ,
    cancelled_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT cohorts_code_key UNIQUE (code),
    CONSTRAINT cohorts_code_check
        CHECK (
            CHAR_LENGTH(code) BETWEEN 1 AND 64
            AND code ~ '^[a-z][a-z0-9]*(-[a-z0-9]+)*$'
        ),
    CONSTRAINT cohorts_name_check
        CHECK (name = BTRIM(name) AND CHAR_LENGTH(name) BETWEEN 1 AND 160),
    CONSTRAINT cohorts_description_check
        CHECK (description = BTRIM(description) AND CHAR_LENGTH(description) <= 4000),
    CONSTRAINT cohorts_capacity_check
        CHECK (capacity BETWEEN 1 AND 10000),
    CONSTRAINT cohorts_schedule_check
        CHECK (
            applications_close_at > applications_open_at
            AND starts_at >= applications_close_at
            AND ends_at > starts_at
        ),
    CONSTRAINT cohorts_status_check
        CHECK (
            status IN (
                'draft',
                'accepting_applications',
                'applications_closed',
                'active',
                'completed',
                'cancelled'
            )
        ),
    CONSTRAINT cohorts_timeline_check
        CHECK (
            updated_at >= created_at
            AND status_changed_at BETWEEN created_at AND updated_at
            AND (
                (
                    status = 'completed'
                    AND completed_at BETWEEN created_at AND updated_at
                    AND cancelled_at IS NULL
                )
                OR
                (
                    status = 'cancelled'
                    AND cancelled_at BETWEEN created_at AND updated_at
                    AND completed_at IS NULL
                )
                OR
                (
                    status NOT IN ('completed', 'cancelled')
                    AND completed_at IS NULL
                    AND cancelled_at IS NULL
                )
            )
        )
);

CREATE INDEX idx_cohorts_status_schedule
    ON academy.cohorts (status, applications_open_at, applications_close_at);

CREATE TABLE academy.courses (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    cohort_id UUID NOT NULL,
    lead_instructor_assignment_id UUID NOT NULL,
    code TEXT NOT NULL,
    name TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'draft',
    status_changed_at TIMESTAMPTZ NOT NULL,
    published_curriculum_version_id UUID,
    published_at TIMESTAMPTZ,
    archived_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT courses_id_cohort_key UNIQUE (id, cohort_id),
    CONSTRAINT courses_cohort_code_key UNIQUE (cohort_id, code),
    CONSTRAINT courses_cohort_fk
        FOREIGN KEY (cohort_id) REFERENCES academy.cohorts (id) ON DELETE RESTRICT,
    CONSTRAINT courses_code_check
        CHECK (
            CHAR_LENGTH(code) BETWEEN 1 AND 64
            AND code ~ '^[a-z][a-z0-9]*(-[a-z0-9]+)*$'
        ),
    CONSTRAINT courses_name_check
        CHECK (name = BTRIM(name) AND CHAR_LENGTH(name) BETWEEN 1 AND 160),
    CONSTRAINT courses_description_check
        CHECK (description = BTRIM(description) AND CHAR_LENGTH(description) <= 4000),
    CONSTRAINT courses_status_check
        CHECK (status IN ('draft', 'published', 'archived')),
    CONSTRAINT courses_timeline_check
        CHECK (
            updated_at >= created_at
            AND status_changed_at BETWEEN created_at AND updated_at
            AND (
                (
                    status = 'draft'
                    AND published_curriculum_version_id IS NULL
                    AND published_at IS NULL
                    AND archived_at IS NULL
                )
                OR
                (
                    status = 'published'
                    AND published_curriculum_version_id IS NOT NULL
                    AND published_at BETWEEN created_at AND updated_at
                    AND archived_at IS NULL
                )
                OR
                (
                    status = 'archived'
                    AND published_curriculum_version_id IS NOT NULL
                    AND published_at BETWEEN created_at AND updated_at
                    AND archived_at BETWEEN published_at AND updated_at
                )
            )
        )
);

CREATE INDEX idx_courses_cohort_status
    ON academy.courses (cohort_id, status, created_at);

CREATE TABLE academy.course_instructor_assignments (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    course_id UUID NOT NULL,
    instructor_user_id UUID NOT NULL,
    role TEXT NOT NULL,
    assigned_by_user_id UUID NOT NULL,
    assigned_at TIMESTAMPTZ NOT NULL,
    revoked_by_user_id UUID,
    revocation_reason TEXT,
    revoked_at TIMESTAMPTZ,
    CONSTRAINT course_instructor_assignments_id_course_key UNIQUE (id, course_id),
    CONSTRAINT course_instructor_assignments_course_fk
        FOREIGN KEY (course_id) REFERENCES academy.courses (id) ON DELETE RESTRICT,
    CONSTRAINT course_instructor_assignments_role_check
        CHECK (role IN ('lead', 'assistant')),
    CONSTRAINT course_instructor_assignments_revocation_check
        CHECK (
            (
                revoked_at IS NULL
                AND revoked_by_user_id IS NULL
                AND revocation_reason IS NULL
            )
            OR
            (
                revoked_at IS NOT NULL
                AND revoked_at >= assigned_at
                AND revoked_by_user_id IS NOT NULL
                AND revocation_reason = BTRIM(revocation_reason)
                AND CHAR_LENGTH(revocation_reason) BETWEEN 1 AND 500
            )
        )
);

CREATE UNIQUE INDEX uq_course_instructors_active_lead
    ON academy.course_instructor_assignments (course_id)
    WHERE role = 'lead' AND revoked_at IS NULL;

CREATE INDEX idx_course_instructors_instructor_active
    ON academy.course_instructor_assignments (instructor_user_id, course_id, role)
    WHERE revoked_at IS NULL;

CREATE INDEX idx_course_instructors_course_history
    ON academy.course_instructor_assignments (course_id, assigned_at);

ALTER TABLE academy.courses
    ADD CONSTRAINT courses_lead_instructor_assignment_fk
        FOREIGN KEY (lead_instructor_assignment_id, id)
        REFERENCES academy.course_instructor_assignments (id, course_id)
        ON DELETE RESTRICT
        DEFERRABLE INITIALLY DEFERRED;

CREATE FUNCTION academy.enforce_active_course_lead()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    IF EXISTS (
        SELECT 1
        FROM academy.courses AS course
        LEFT JOIN academy.course_instructor_assignments AS assignment
          ON assignment.id = course.lead_instructor_assignment_id
         AND assignment.course_id = course.id
        WHERE assignment.id IS NULL
           OR assignment.role <> 'lead'
           OR assignment.revoked_at IS NOT NULL
    ) THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514',
            CONSTRAINT = 'courses_active_lead_check',
            MESSAGE = 'every course must reference its active lead instructor assignment';
    END IF;
    RETURN NULL;
END;
$$;

CREATE CONSTRAINT TRIGGER courses_active_lead_check
    AFTER INSERT OR UPDATE ON academy.courses
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW
    EXECUTE FUNCTION academy.enforce_active_course_lead();

CREATE CONSTRAINT TRIGGER course_assignments_active_lead_check
    AFTER INSERT OR UPDATE OR DELETE ON academy.course_instructor_assignments
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW
    EXECUTE FUNCTION academy.enforce_active_course_lead();

CREATE TABLE academy.curriculum_versions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    course_id UUID NOT NULL,
    version_number INTEGER NOT NULL,
    source_version_id UUID,
    created_by_user_id UUID NOT NULL,
    status TEXT NOT NULL DEFAULT 'draft',
    status_changed_at TIMESTAMPTZ NOT NULL,
    submitted_at TIMESTAMPTZ,
    latest_review_id UUID,
    approved_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT curriculum_versions_id_course_key UNIQUE (id, course_id),
    CONSTRAINT curriculum_versions_course_number_key UNIQUE (course_id, version_number),
    CONSTRAINT curriculum_versions_course_fk
        FOREIGN KEY (course_id) REFERENCES academy.courses (id) ON DELETE RESTRICT,
    CONSTRAINT curriculum_versions_source_fk
        FOREIGN KEY (source_version_id)
        REFERENCES academy.curriculum_versions (id)
        ON DELETE RESTRICT
        DEFERRABLE INITIALLY DEFERRED,
    CONSTRAINT curriculum_versions_number_check
        CHECK (version_number > 0),
    CONSTRAINT curriculum_versions_source_check
        CHECK (source_version_id IS NULL OR source_version_id <> id),
    CONSTRAINT curriculum_versions_status_check
        CHECK (status IN ('draft', 'in_review', 'changes_requested', 'approved')),
    CONSTRAINT curriculum_versions_timeline_check
        CHECK (
            updated_at >= created_at
            AND status_changed_at BETWEEN created_at AND updated_at
            AND (submitted_at IS NULL OR submitted_at BETWEEN created_at AND updated_at)
            AND (approved_at IS NULL OR approved_at BETWEEN created_at AND updated_at)
            AND (
                (
                    status = 'draft'
                    AND submitted_at IS NULL
                    AND latest_review_id IS NULL
                    AND approved_at IS NULL
                )
                OR
                (
                    status = 'in_review'
                    AND submitted_at IS NOT NULL
                    AND approved_at IS NULL
                )
                OR
                (
                    status = 'changes_requested'
                    AND submitted_at IS NOT NULL
                    AND latest_review_id IS NOT NULL
                    AND approved_at IS NULL
                )
                OR
                (
                    status = 'approved'
                    AND submitted_at IS NOT NULL
                    AND latest_review_id IS NOT NULL
                    AND approved_at IS NOT NULL
                )
            )
        )
);

CREATE INDEX idx_curriculum_versions_course_status
    ON academy.curriculum_versions (course_id, status, version_number);

CREATE INDEX idx_curriculum_versions_source
    ON academy.curriculum_versions (source_version_id)
    WHERE source_version_id IS NOT NULL;

CREATE TABLE academy.curriculum_reviews (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    curriculum_version_id UUID NOT NULL,
    decision TEXT NOT NULL,
    reviewer_user_id UUID NOT NULL,
    feedback TEXT NOT NULL DEFAULT '',
    decided_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT curriculum_reviews_id_version_key UNIQUE (id, curriculum_version_id),
    CONSTRAINT curriculum_reviews_version_fk
        FOREIGN KEY (curriculum_version_id)
        REFERENCES academy.curriculum_versions (id)
        ON DELETE RESTRICT,
    CONSTRAINT curriculum_reviews_decision_check
        CHECK (decision IN ('changes_requested', 'approved')),
    CONSTRAINT curriculum_reviews_feedback_check
        CHECK (
            feedback = BTRIM(feedback)
            AND CHAR_LENGTH(feedback) <= 500
            AND (decision <> 'changes_requested' OR CHAR_LENGTH(feedback) >= 1)
        )
);

CREATE INDEX idx_curriculum_reviews_version_decided
    ON academy.curriculum_reviews (curriculum_version_id, decided_at);

CREATE OR REPLACE FUNCTION academy.prevent_curriculum_review_mutation()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    RAISE EXCEPTION USING
        ERRCODE = '23514',
        CONSTRAINT = 'curriculum_reviews_immutable_check',
        MESSAGE = 'curriculum review decisions are immutable';
END;
$$;

CREATE TRIGGER curriculum_reviews_immutable_check
    BEFORE UPDATE OR DELETE ON academy.curriculum_reviews
    FOR EACH ROW
    EXECUTE FUNCTION academy.prevent_curriculum_review_mutation();

ALTER TABLE academy.curriculum_versions
    ADD CONSTRAINT curriculum_versions_latest_review_fk
        FOREIGN KEY (latest_review_id, id)
        REFERENCES academy.curriculum_reviews (id, curriculum_version_id)
        ON DELETE RESTRICT
        DEFERRABLE INITIALLY DEFERRED;

ALTER TABLE academy.courses
    ADD CONSTRAINT courses_published_curriculum_fk
        FOREIGN KEY (published_curriculum_version_id, id)
        REFERENCES academy.curriculum_versions (id, course_id)
        ON DELETE RESTRICT
        DEFERRABLE INITIALLY DEFERRED;

CREATE FUNCTION academy.enforce_curriculum_integrity()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    IF EXISTS (
        SELECT 1
        FROM academy.curriculum_versions AS version
        JOIN academy.curriculum_versions AS source
          ON source.id = version.source_version_id
        WHERE source.status <> 'approved'
           OR version.created_at < source.updated_at
    ) THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514',
            CONSTRAINT = 'curriculum_versions_approved_source_check',
            MESSAGE = 'curriculum clones require an approved source that predates the clone';
    END IF;

    IF EXISTS (
        SELECT 1
        FROM academy.curriculum_reviews AS review
        JOIN academy.curriculum_versions AS version
          ON version.id = review.curriculum_version_id
        WHERE review.reviewer_user_id = version.created_by_user_id
           OR review.decided_at < version.created_at
           OR review.decided_at > version.updated_at
    ) THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514',
            CONSTRAINT = 'curriculum_reviews_separation_check',
            MESSAGE = 'curriculum review requires a different reviewer and a valid decision time';
    END IF;

    IF EXISTS (
        SELECT 1
        FROM academy.curriculum_versions AS version
        LEFT JOIN academy.curriculum_reviews AS review
          ON review.id = version.latest_review_id
         AND review.curriculum_version_id = version.id
        WHERE (
                version.status = 'changes_requested'
                AND (review.id IS NULL OR review.decision <> 'changes_requested')
              )
           OR (
                version.status = 'approved'
                AND (
                    review.id IS NULL
                    OR review.decision <> 'approved'
                    OR review.decided_at <> version.approved_at
                )
              )
           OR (
                version.status = 'in_review'
                AND review.id IS NOT NULL
                AND review.decision <> 'changes_requested'
              )
    ) THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514',
            CONSTRAINT = 'curriculum_versions_review_state_check',
            MESSAGE = 'curriculum review state must match its latest immutable review';
    END IF;

    IF EXISTS (
        SELECT 1
        FROM academy.courses AS course
        JOIN academy.curriculum_versions AS version
          ON version.id = course.published_curriculum_version_id
         AND version.course_id = course.id
        WHERE version.status <> 'approved'
           OR course.published_at < version.updated_at
    ) THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514',
            CONSTRAINT = 'courses_approved_curriculum_check',
            MESSAGE = 'published courses require their own previously approved curriculum version';
    END IF;

    RETURN NULL;
END;
$$;

CREATE CONSTRAINT TRIGGER curriculum_versions_integrity_check
    AFTER INSERT OR UPDATE OR DELETE ON academy.curriculum_versions
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW
    EXECUTE FUNCTION academy.enforce_curriculum_integrity();

CREATE CONSTRAINT TRIGGER curriculum_reviews_integrity_check
    AFTER INSERT OR UPDATE OR DELETE ON academy.curriculum_reviews
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW
    EXECUTE FUNCTION academy.enforce_curriculum_integrity();

CREATE CONSTRAINT TRIGGER courses_curriculum_integrity_check
    AFTER INSERT OR UPDATE ON academy.courses
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW
    EXECUTE FUNCTION academy.enforce_curriculum_integrity();

CREATE TABLE academy.applications (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    cohort_id UUID NOT NULL,
    course_id UUID NOT NULL,
    applicant_user_id UUID NOT NULL,
    status TEXT NOT NULL DEFAULT 'submitted',
    submitted_at TIMESTAMPTZ NOT NULL,
    decided_at TIMESTAMPTZ,
    decided_by_user_id UUID,
    decision_reason TEXT NOT NULL DEFAULT '',
    withdrawn_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT applications_id_hierarchy_user_key
        UNIQUE (id, cohort_id, course_id, applicant_user_id),
    CONSTRAINT applications_course_cohort_fk
        FOREIGN KEY (course_id, cohort_id)
        REFERENCES academy.courses (id, cohort_id)
        ON DELETE RESTRICT,
    CONSTRAINT applications_status_check
        CHECK (status IN ('submitted', 'accepted', 'rejected', 'withdrawn')),
    CONSTRAINT applications_timeline_check
        CHECK (
            updated_at >= created_at
            AND submitted_at BETWEEN created_at AND updated_at
            AND (decided_at IS NULL OR decided_at BETWEEN created_at AND updated_at)
            AND (withdrawn_at IS NULL OR withdrawn_at BETWEEN created_at AND updated_at)
            AND (
                (
                    status = 'submitted'
                    AND decided_at IS NULL
                    AND decided_by_user_id IS NULL
                    AND decision_reason = ''
                    AND withdrawn_at IS NULL
                )
                OR
                (
                    status = 'accepted'
                    AND decided_at IS NOT NULL
                    AND decided_by_user_id IS NOT NULL
                    AND decision_reason = ''
                    AND withdrawn_at IS NULL
                )
                OR
                (
                    status = 'rejected'
                    AND decided_at IS NOT NULL
                    AND decided_by_user_id IS NOT NULL
                    AND decision_reason = BTRIM(decision_reason)
                    AND CHAR_LENGTH(decision_reason) BETWEEN 1 AND 500
                    AND withdrawn_at IS NULL
                )
                OR
                (
                    status = 'withdrawn'
                    AND decided_at IS NULL
                    AND decided_by_user_id IS NULL
                    AND decision_reason = ''
                    AND withdrawn_at IS NOT NULL
                )
            )
        )
);

CREATE INDEX idx_applications_course_status
    ON academy.applications (course_id, status, submitted_at);

CREATE INDEX idx_applications_cohort_status
    ON academy.applications (cohort_id, status, submitted_at);

CREATE INDEX idx_applications_applicant
    ON academy.applications (applicant_user_id, submitted_at);

CREATE TABLE academy.enrollments (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    application_id UUID NOT NULL,
    cohort_id UUID NOT NULL,
    course_id UUID NOT NULL,
    user_id UUID NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending',
    status_changed_at TIMESTAMPTZ NOT NULL,
    activated_at TIMESTAMPTZ,
    suspended_at TIMESTAMPTZ,
    suspension_reason TEXT NOT NULL DEFAULT '',
    completed_at TIMESTAMPTZ,
    cancelled_at TIMESTAMPTZ,
    cancellation_reason TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CONSTRAINT enrollments_application_key UNIQUE (application_id),
    CONSTRAINT enrollments_application_hierarchy_user_fk
        FOREIGN KEY (application_id, cohort_id, course_id, user_id)
        REFERENCES academy.applications (
            id,
            cohort_id,
            course_id,
            applicant_user_id
        )
        ON DELETE RESTRICT,
    CONSTRAINT enrollments_status_check
        CHECK (status IN ('pending', 'active', 'suspended', 'completed', 'cancelled')),
    CONSTRAINT enrollments_timeline_check
        CHECK (
            updated_at >= created_at
            AND status_changed_at BETWEEN created_at AND updated_at
            AND (activated_at IS NULL OR activated_at BETWEEN created_at AND updated_at)
            AND (suspended_at IS NULL OR suspended_at BETWEEN created_at AND updated_at)
            AND (completed_at IS NULL OR completed_at BETWEEN created_at AND updated_at)
            AND (cancelled_at IS NULL OR cancelled_at BETWEEN created_at AND updated_at)
            AND (
                (
                    status = 'pending'
                    AND activated_at IS NULL
                    AND suspended_at IS NULL
                    AND suspension_reason = ''
                    AND completed_at IS NULL
                    AND cancelled_at IS NULL
                    AND cancellation_reason = ''
                )
                OR
                (
                    status = 'active'
                    AND activated_at IS NOT NULL
                    AND suspended_at IS NULL
                    AND suspension_reason = ''
                    AND completed_at IS NULL
                    AND cancelled_at IS NULL
                    AND cancellation_reason = ''
                )
                OR
                (
                    status = 'suspended'
                    AND activated_at IS NOT NULL
                    AND suspended_at BETWEEN activated_at AND updated_at
                    AND suspension_reason = BTRIM(suspension_reason)
                    AND CHAR_LENGTH(suspension_reason) BETWEEN 1 AND 500
                    AND completed_at IS NULL
                    AND cancelled_at IS NULL
                    AND cancellation_reason = ''
                )
                OR
                (
                    status = 'completed'
                    AND activated_at IS NOT NULL
                    AND completed_at BETWEEN activated_at AND updated_at
                    AND suspended_at IS NULL
                    AND suspension_reason = ''
                    AND cancelled_at IS NULL
                    AND cancellation_reason = ''
                )
                OR
                (
                    status = 'cancelled'
                    AND completed_at IS NULL
                    AND suspended_at IS NULL
                    AND suspension_reason = ''
                    AND cancelled_at IS NOT NULL
                    AND cancellation_reason = BTRIM(cancellation_reason)
                    AND CHAR_LENGTH(cancellation_reason) BETWEEN 1 AND 500
                )
            )
        )
);

CREATE INDEX idx_enrollments_course_user_status
    ON academy.enrollments (course_id, user_id, status);

CREATE INDEX idx_enrollments_cohort_status
    ON academy.enrollments (cohort_id, status, created_at);

CREATE FUNCTION academy.enforce_accepted_enrollment_application()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    IF EXISTS (
        SELECT 1
        FROM academy.enrollments AS enrollment
        JOIN academy.applications AS application
          ON application.id = enrollment.application_id
         AND application.cohort_id = enrollment.cohort_id
         AND application.course_id = enrollment.course_id
         AND application.applicant_user_id = enrollment.user_id
        WHERE application.status <> 'accepted'
    ) THEN
        RAISE EXCEPTION USING
            ERRCODE = '23514',
            CONSTRAINT = 'enrollments_accepted_application_check',
            MESSAGE = 'enrollment requires an accepted application';
    END IF;
    RETURN NULL;
END;
$$;

CREATE CONSTRAINT TRIGGER enrollments_accepted_application_check
    AFTER INSERT OR UPDATE ON academy.enrollments
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW
    EXECUTE FUNCTION academy.enforce_accepted_enrollment_application();

CREATE CONSTRAINT TRIGGER applications_accepted_enrollment_check
    AFTER UPDATE OR DELETE ON academy.applications
    DEFERRABLE INITIALLY DEFERRED
    FOR EACH ROW
    EXECUTE FUNCTION academy.enforce_accepted_enrollment_application();

COMMIT;
