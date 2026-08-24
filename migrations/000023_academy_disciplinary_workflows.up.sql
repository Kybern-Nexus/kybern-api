BEGIN;

INSERT INTO auth.permissions (
    id, permission_key, name, description, created_at, updated_at
) VALUES (
    '00000000-0000-4000-8000-000000000023'::uuid,
    'academy.discipline.manage',
    'Manage Academy discipline',
    'Issues and resolves enrollment-scoped disciplinary actions.',
    TIMESTAMPTZ '2026-08-24 00:00:00+00',
    TIMESTAMPTZ '2026-08-24 00:00:00+00'
);

ALTER TABLE academy.enrollments
    ADD COLUMN disqualified_at TIMESTAMPTZ,
    ADD COLUMN disqualification_reason TEXT NOT NULL DEFAULT '';

ALTER TABLE academy.enrollments
    DROP CONSTRAINT enrollments_status_check,
    DROP CONSTRAINT enrollments_timeline_check;

ALTER TABLE academy.enrollments
    ADD CONSTRAINT enrollments_status_check
        CHECK (status IN ('pending', 'active', 'suspended', 'completed', 'cancelled', 'disqualified')),
    ADD CONSTRAINT enrollments_timeline_check
        CHECK (
            updated_at >= created_at
            AND status_changed_at BETWEEN created_at AND updated_at
            AND (activated_at IS NULL OR activated_at BETWEEN created_at AND updated_at)
            AND (suspended_at IS NULL OR suspended_at BETWEEN created_at AND updated_at)
            AND (completed_at IS NULL OR completed_at BETWEEN created_at AND updated_at)
            AND (cancelled_at IS NULL OR cancelled_at BETWEEN created_at AND updated_at)
            AND (disqualified_at IS NULL OR disqualified_at BETWEEN created_at AND updated_at)
            AND (
                (status = 'pending' AND activated_at IS NULL AND suspended_at IS NULL AND suspension_reason = '' AND completed_at IS NULL AND cancelled_at IS NULL AND cancellation_reason = '' AND disqualified_at IS NULL AND disqualification_reason = '')
                OR
                (status = 'active' AND activated_at IS NOT NULL AND suspended_at IS NULL AND suspension_reason = '' AND completed_at IS NULL AND cancelled_at IS NULL AND cancellation_reason = '' AND disqualified_at IS NULL AND disqualification_reason = '')
                OR
                (status = 'suspended' AND activated_at IS NOT NULL AND suspended_at BETWEEN activated_at AND updated_at AND suspension_reason = BTRIM(suspension_reason) AND CHAR_LENGTH(suspension_reason) BETWEEN 1 AND 500 AND completed_at IS NULL AND cancelled_at IS NULL AND cancellation_reason = '' AND disqualified_at IS NULL AND disqualification_reason = '')
                OR
                (status = 'completed' AND activated_at IS NOT NULL AND completed_at BETWEEN activated_at AND updated_at AND suspended_at IS NULL AND suspension_reason = '' AND cancelled_at IS NULL AND cancellation_reason = '' AND disqualified_at IS NULL AND disqualification_reason = '')
                OR
                (status = 'cancelled' AND completed_at IS NULL AND suspended_at IS NULL AND suspension_reason = '' AND cancelled_at IS NOT NULL AND cancellation_reason = BTRIM(cancellation_reason) AND CHAR_LENGTH(cancellation_reason) BETWEEN 1 AND 500 AND disqualified_at IS NULL AND disqualification_reason = '')
                OR
                (status = 'disqualified' AND activated_at IS NOT NULL AND disqualified_at BETWEEN activated_at AND updated_at AND disqualification_reason = BTRIM(disqualification_reason) AND CHAR_LENGTH(disqualification_reason) BETWEEN 1 AND 500 AND suspended_at IS NULL AND suspension_reason = '' AND completed_at IS NULL AND cancelled_at IS NULL AND cancellation_reason = '')
            )
        ),
    ADD CONSTRAINT enrollments_disciplinary_hierarchy_key
        UNIQUE (id, cohort_id, course_id, user_id);

CREATE TABLE academy.disciplinary_actions (
    id UUID PRIMARY KEY,
    enrollment_id UUID NOT NULL,
    cohort_id UUID NOT NULL,
    course_id UUID NOT NULL,
    user_id UUID NOT NULL,
    action_type TEXT NOT NULL,
    status TEXT NOT NULL,
    reason TEXT NOT NULL,
    issued_by_user_id UUID NOT NULL,
    issued_at TIMESTAMPTZ NOT NULL,
    resolved_by_user_id UUID,
    resolution_note TEXT NOT NULL DEFAULT '',
    resolved_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT disciplinary_actions_enrollment_hierarchy_fk
        FOREIGN KEY (enrollment_id, cohort_id, course_id, user_id)
        REFERENCES academy.enrollments (id, cohort_id, course_id, user_id)
        ON DELETE RESTRICT,
    CONSTRAINT disciplinary_actions_type_check
        CHECK (action_type IN ('warning', 'probation', 'suspension', 'disqualification')),
    CONSTRAINT disciplinary_actions_status_check
        CHECK (status IN ('recorded', 'active', 'resolved')),
    CONSTRAINT disciplinary_actions_reason_check
        CHECK (reason = BTRIM(reason) AND CHAR_LENGTH(reason) BETWEEN 1 AND 500),
    CONSTRAINT disciplinary_actions_timeline_check
        CHECK (
            created_at = issued_at
            AND updated_at >= created_at
            AND (
                (action_type = 'warning' AND status = 'recorded' AND resolved_by_user_id IS NULL AND resolution_note = '' AND resolved_at IS NULL AND updated_at = created_at)
                OR
                (action_type <> 'warning' AND status = 'active' AND resolved_by_user_id IS NULL AND resolution_note = '' AND resolved_at IS NULL AND updated_at = created_at)
                OR
                (action_type <> 'warning' AND status = 'resolved' AND resolved_by_user_id IS NOT NULL AND resolution_note = BTRIM(resolution_note) AND CHAR_LENGTH(resolution_note) BETWEEN 1 AND 500 AND resolved_at BETWEEN created_at AND updated_at AND updated_at = resolved_at)
            )
        )
);

CREATE UNIQUE INDEX uq_disciplinary_actions_active_type
    ON academy.disciplinary_actions (enrollment_id, action_type)
    WHERE status = 'active';

CREATE INDEX idx_disciplinary_actions_enrollment_history
    ON academy.disciplinary_actions (enrollment_id, issued_at DESC, id);

CREATE INDEX idx_disciplinary_actions_user_history
    ON academy.disciplinary_actions (user_id, issued_at DESC, id);

COMMIT;
