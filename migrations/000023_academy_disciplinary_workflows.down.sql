BEGIN;

DROP TABLE IF EXISTS academy.disciplinary_actions;

ALTER TABLE academy.enrollments
    DROP CONSTRAINT IF EXISTS enrollments_disciplinary_hierarchy_key,
    DROP CONSTRAINT enrollments_status_check,
    DROP CONSTRAINT enrollments_timeline_check;

ALTER TABLE academy.enrollments
    ADD CONSTRAINT enrollments_status_check
        CHECK (status IN ('pending', 'active', 'suspended', 'completed', 'cancelled')),
    ADD CONSTRAINT enrollments_timeline_check
        CHECK (
            updated_at >= created_at
            AND status_changed_at BETWEEN created_at AND updated_at
            AND (activated_at IS NULL OR activated_at BETWEEN created_at AND updated_at)
            AND (suspended_at IS NULL OR suspended_at BETWEEN created_at AND updated_at)
            AND (completed_at IS NULL OR completed_at BETWEEN created_at AND updated_at)
            AND (cancelled_at IS NULL OR cancelled_at BETWEEN created_at AND updated_at)
            AND (
                (status = 'pending' AND activated_at IS NULL AND suspended_at IS NULL AND suspension_reason = '' AND completed_at IS NULL AND cancelled_at IS NULL AND cancellation_reason = '')
                OR
                (status = 'active' AND activated_at IS NOT NULL AND suspended_at IS NULL AND suspension_reason = '' AND completed_at IS NULL AND cancelled_at IS NULL AND cancellation_reason = '')
                OR
                (status = 'suspended' AND activated_at IS NOT NULL AND suspended_at BETWEEN activated_at AND updated_at AND suspension_reason = BTRIM(suspension_reason) AND CHAR_LENGTH(suspension_reason) BETWEEN 1 AND 500 AND completed_at IS NULL AND cancelled_at IS NULL AND cancellation_reason = '')
                OR
                (status = 'completed' AND activated_at IS NOT NULL AND completed_at BETWEEN activated_at AND updated_at AND suspended_at IS NULL AND suspension_reason = '' AND cancelled_at IS NULL AND cancellation_reason = '')
                OR
                (status = 'cancelled' AND completed_at IS NULL AND suspended_at IS NULL AND suspension_reason = '' AND cancelled_at IS NOT NULL AND cancellation_reason = BTRIM(cancellation_reason) AND CHAR_LENGTH(cancellation_reason) BETWEEN 1 AND 500)
            )
        );

ALTER TABLE academy.enrollments
    DROP COLUMN disqualification_reason,
    DROP COLUMN disqualified_at;

DELETE FROM auth.permissions
WHERE permission_key = 'academy.discipline.manage';

COMMIT;
