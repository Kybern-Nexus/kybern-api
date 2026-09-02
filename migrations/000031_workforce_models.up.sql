BEGIN;

CREATE SCHEMA workforce;

CREATE TABLE workforce.members (
    id UUID PRIMARY KEY,
    identity_user_id UUID NOT NULL,
    relationship_kind TEXT NOT NULL,
    status TEXT NOT NULL,
    status_changed_at TIMESTAMPTZ NOT NULL,
    activated_at TIMESTAMPTZ,
    suspended_at TIMESTAMPTZ,
    ended_at TIMESTAMPTZ,
    version BIGINT NOT NULL DEFAULT 1,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT workforce_members_relationship_check CHECK (
        relationship_kind IN ('employee', 'contractor')
    ),
    CONSTRAINT workforce_members_status_check CHECK (
        status IN ('pending', 'active', 'suspended', 'ended')
    ),
    CONSTRAINT workforce_members_version_check CHECK (version >= 1),
    CONSTRAINT workforce_members_timeline_check CHECK (
        updated_at >= created_at
        AND status_changed_at BETWEEN created_at AND updated_at
        AND (activated_at IS NULL OR activated_at BETWEEN created_at AND updated_at)
        AND (suspended_at IS NULL OR suspended_at BETWEEN created_at AND updated_at)
        AND (ended_at IS NULL OR ended_at BETWEEN created_at AND updated_at)
        AND (suspended_at IS NULL OR (
            activated_at IS NOT NULL AND suspended_at >= activated_at
        ))
        AND (ended_at IS NULL OR (
            (activated_at IS NULL OR ended_at >= activated_at)
            AND (suspended_at IS NULL OR ended_at >= suspended_at)
        ))
    ),
    CONSTRAINT workforce_members_state_check CHECK (
        (status = 'pending'
            AND status_changed_at = created_at
            AND activated_at IS NULL
            AND suspended_at IS NULL
            AND ended_at IS NULL)
        OR (status = 'active'
            AND activated_at IS NOT NULL
            AND status_changed_at >= activated_at
            AND suspended_at IS NULL
            AND ended_at IS NULL)
        OR (status = 'suspended'
            AND activated_at IS NOT NULL
            AND suspended_at IS NOT NULL
            AND status_changed_at = suspended_at
            AND ended_at IS NULL)
        OR (status = 'ended'
            AND status_changed_at = ended_at
            AND ended_at IS NOT NULL)
    )
);

CREATE UNIQUE INDEX idx_workforce_members_current_identity_user
    ON workforce.members (identity_user_id)
    WHERE status <> 'ended';

CREATE INDEX idx_workforce_members_identity_history
    ON workforce.members (identity_user_id, created_at DESC, id);

CREATE INDEX idx_workforce_members_active
    ON workforce.members (updated_at, id)
    WHERE status = 'active';

CREATE TABLE workforce.arm_memberships (
    id UUID PRIMARY KEY,
    member_id UUID NOT NULL REFERENCES workforce.members (id) ON DELETE RESTRICT,
    arm TEXT NOT NULL,
    status TEXT NOT NULL,
    starts_at TIMESTAMPTZ NOT NULL,
    scheduled_ends_at TIMESTAMPTZ,
    ended_at TIMESTAMPTZ,
    version BIGINT NOT NULL DEFAULT 1,
    created_at TIMESTAMPTZ NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT workforce_arm_memberships_arm_check CHECK (
        arm IN ('academy', 'consulting', 'contracting', 'staffing')
    ),
    CONSTRAINT workforce_arm_memberships_status_check CHECK (
        status IN ('active', 'ended')
    ),
    CONSTRAINT workforce_arm_memberships_version_check CHECK (version >= 1),
    CONSTRAINT workforce_arm_memberships_timeline_check CHECK (
        updated_at >= created_at
        AND (scheduled_ends_at IS NULL OR scheduled_ends_at > starts_at)
        AND (ended_at IS NULL OR ended_at BETWEEN created_at AND updated_at)
    ),
    CONSTRAINT workforce_arm_memberships_state_check CHECK (
        (status = 'active' AND ended_at IS NULL)
        OR (status = 'ended' AND ended_at IS NOT NULL)
    )
);

CREATE INDEX idx_workforce_arm_memberships_member_history
    ON workforce.arm_memberships (member_id, arm, starts_at DESC, id);

CREATE INDEX idx_workforce_arm_memberships_active_arm
    ON workforce.arm_memberships (arm, starts_at, id)
    WHERE status = 'active';

CREATE INDEX idx_workforce_arm_memberships_scheduled_end
    ON workforce.arm_memberships (scheduled_ends_at, id)
    WHERE status = 'active' AND scheduled_ends_at IS NOT NULL;

CREATE FUNCTION workforce.arm_membership_window(
    membership_starts_at TIMESTAMPTZ,
    membership_scheduled_ends_at TIMESTAMPTZ,
    membership_ended_at TIMESTAMPTZ
) RETURNS TSTZRANGE
LANGUAGE sql
IMMUTABLE
PARALLEL SAFE
AS $$
    SELECT CASE
        WHEN LEAST(
            COALESCE(membership_scheduled_ends_at, 'infinity'::timestamptz),
            COALESCE(membership_ended_at, 'infinity'::timestamptz)
        ) <= membership_starts_at
        THEN 'empty'::tstzrange
        ELSE tstzrange(
            membership_starts_at,
            LEAST(
                COALESCE(membership_scheduled_ends_at, 'infinity'::timestamptz),
                COALESCE(membership_ended_at, 'infinity'::timestamptz)
            ),
            '[)'
        )
    END
$$;

CREATE FUNCTION workforce.enforce_arm_membership_non_overlap() RETURNS trigger
LANGUAGE plpgsql AS $$
DECLARE
    candidate_window TSTZRANGE;
BEGIN
    candidate_window := workforce.arm_membership_window(
        NEW.starts_at,
        NEW.scheduled_ends_at,
        NEW.ended_at
    );
    IF isempty(candidate_window) THEN
        RETURN NEW;
    END IF;

    PERFORM 1
    FROM workforce.members
    WHERE id = NEW.member_id
    FOR UPDATE;

    IF EXISTS (
        SELECT 1
        FROM workforce.arm_memberships AS existing
        WHERE existing.member_id = NEW.member_id
          AND existing.arm = NEW.arm
          AND existing.id <> NEW.id
          AND workforce.arm_membership_window(
              existing.starts_at,
              existing.scheduled_ends_at,
              existing.ended_at
          ) && candidate_window
    ) THEN
        RAISE EXCEPTION 'workforce arm membership overlaps an existing interval'
            USING ERRCODE = '23P01';
    END IF;

    RETURN NEW;
END;
$$;

CREATE CONSTRAINT TRIGGER workforce_arm_memberships_non_overlap
AFTER INSERT OR UPDATE OF member_id, arm, starts_at, scheduled_ends_at, ended_at
ON workforce.arm_memberships
DEFERRABLE INITIALLY IMMEDIATE
FOR EACH ROW EXECUTE FUNCTION workforce.enforce_arm_membership_non_overlap();

CREATE FUNCTION workforce.prevent_history_delete() RETURNS trigger
LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'workforce history cannot be deleted'
        USING ERRCODE = '23514';
END;
$$;

CREATE TRIGGER workforce_members_prevent_delete
BEFORE DELETE ON workforce.members
FOR EACH ROW EXECUTE FUNCTION workforce.prevent_history_delete();

CREATE TRIGGER workforce_arm_memberships_prevent_delete
BEFORE DELETE ON workforce.arm_memberships
FOR EACH ROW EXECUTE FUNCTION workforce.prevent_history_delete();

COMMIT;
