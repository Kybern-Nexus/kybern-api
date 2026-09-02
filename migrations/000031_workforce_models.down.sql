BEGIN;

DROP TRIGGER IF EXISTS workforce_arm_memberships_prevent_delete
    ON workforce.arm_memberships;
DROP TRIGGER IF EXISTS workforce_members_prevent_delete
    ON workforce.members;
DROP TRIGGER IF EXISTS workforce_arm_memberships_non_overlap
    ON workforce.arm_memberships;

DROP FUNCTION IF EXISTS workforce.prevent_history_delete();
DROP FUNCTION IF EXISTS workforce.enforce_arm_membership_non_overlap();
DROP FUNCTION IF EXISTS workforce.arm_membership_window(
    TIMESTAMPTZ,
    TIMESTAMPTZ,
    TIMESTAMPTZ
);

DROP TABLE IF EXISTS workforce.arm_memberships;
DROP TABLE IF EXISTS workforce.members;
DROP SCHEMA IF EXISTS workforce;

COMMIT;
