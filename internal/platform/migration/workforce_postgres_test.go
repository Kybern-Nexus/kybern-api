package migration_test

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

const (
	testWorkforceMemberID       = "81000000-0000-4000-8000-000000000001"
	testWorkforceReplacementID  = "81000000-0000-4000-8000-000000000002"
	testWorkforceActiveMemberID = "81000000-0000-4000-8000-000000000003"
	testWorkforceUserID         = "82000000-0000-4000-8000-000000000001"
	testWorkforceActiveUserID   = "82000000-0000-4000-8000-000000000002"
	testWorkforceMembershipID   = "83000000-0000-4000-8000-000000000001"
)

func assertWorkforceStorage(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
	want bool,
) {
	t.Helper()

	var schema, members, memberships bool
	var currentUserIndex, memberHistoryIndex, activeMemberIndex bool
	var membershipHistoryIndex, activeArmIndex, scheduledEndIndex bool
	var windowFunction, overlapFunction, deleteFunction bool
	if err := database.QueryRow(ctx, `SELECT
        EXISTS (SELECT 1 FROM information_schema.schemata WHERE schema_name='workforce'),
        to_regclass('workforce.members') IS NOT NULL,
        to_regclass('workforce.arm_memberships') IS NOT NULL,
        to_regclass('workforce.idx_workforce_members_current_identity_user') IS NOT NULL,
        to_regclass('workforce.idx_workforce_members_identity_history') IS NOT NULL,
        to_regclass('workforce.idx_workforce_members_active') IS NOT NULL,
        to_regclass('workforce.idx_workforce_arm_memberships_member_history') IS NOT NULL,
        to_regclass('workforce.idx_workforce_arm_memberships_active_arm') IS NOT NULL,
        to_regclass('workforce.idx_workforce_arm_memberships_scheduled_end') IS NOT NULL,
        to_regprocedure('workforce.arm_membership_window(timestamp with time zone,timestamp with time zone,timestamp with time zone)') IS NOT NULL,
        to_regprocedure('workforce.enforce_arm_membership_non_overlap()') IS NOT NULL,
        to_regprocedure('workforce.prevent_history_delete()') IS NOT NULL`,
	).Scan(
		&schema,
		&members,
		&memberships,
		&currentUserIndex,
		&memberHistoryIndex,
		&activeMemberIndex,
		&membershipHistoryIndex,
		&activeArmIndex,
		&scheduledEndIndex,
		&windowFunction,
		&overlapFunction,
		&deleteFunction,
	); err != nil {
		t.Fatalf("query Workforce storage: %v", err)
	}
	for index, value := range []bool{
		schema,
		members,
		memberships,
		currentUserIndex,
		memberHistoryIndex,
		activeMemberIndex,
		membershipHistoryIndex,
		activeArmIndex,
		scheduledEndIndex,
		windowFunction,
		overlapFunction,
		deleteFunction,
	} {
		if value != want {
			t.Fatalf("Workforce storage item %d exists = %t, want %t", index, value, want)
		}
	}
	if !want {
		return
	}

	var triggerCount, crossSchemaForeignKeys int
	if err := database.QueryRow(ctx, `SELECT COUNT(*)
        FROM pg_trigger
        WHERE tgname = ANY($1) AND NOT tgisinternal`, []string{
		"workforce_arm_memberships_non_overlap",
		"workforce_members_prevent_delete",
		"workforce_arm_memberships_prevent_delete",
	}).Scan(&triggerCount); err != nil {
		t.Fatalf("query Workforce triggers: %v", err)
	}
	if triggerCount != 3 {
		t.Fatalf("Workforce trigger count = %d, want 3", triggerCount)
	}
	if err := database.QueryRow(ctx, `SELECT COUNT(*)
        FROM pg_constraint AS constraint_record
        JOIN pg_class AS source_table ON source_table.oid = constraint_record.conrelid
        JOIN pg_namespace AS source_schema ON source_schema.oid = source_table.relnamespace
        JOIN pg_class AS target_table ON target_table.oid = constraint_record.confrelid
        JOIN pg_namespace AS target_schema ON target_schema.oid = target_table.relnamespace
        WHERE constraint_record.contype = 'f'
          AND source_schema.nspname = 'workforce'
          AND target_schema.nspname <> 'workforce'`,
	).Scan(&crossSchemaForeignKeys); err != nil {
		t.Fatalf("query Workforce cross-schema foreign keys: %v", err)
	}
	if crossSchemaForeignKeys != 0 {
		t.Fatalf("Workforce cross-schema foreign keys = %d, want 0", crossSchemaForeignKeys)
	}
}

func assertWorkforceConstraints(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
) {
	t.Helper()

	createdAt := time.Date(2026, time.September, 2, 12, 0, 0, 0, time.UTC)
	_, err := database.Exec(ctx, `INSERT INTO workforce.members (
        id, identity_user_id, relationship_kind, status, status_changed_at,
        version, created_at, updated_at
    ) VALUES ($1::uuid, $2::uuid, 'employee', 'pending', $3, 1, $3, $3)`,
		testWorkforceMemberID,
		testWorkforceUserID,
		createdAt,
	)
	if err != nil {
		t.Fatalf("insert pending Workforce member: %v", err)
	}

	_, err = database.Exec(ctx, `INSERT INTO workforce.members (
        id, identity_user_id, relationship_kind, status, status_changed_at,
        version, created_at, updated_at
    ) VALUES (
        '81000000-0000-4000-8000-000000000010'::uuid,
        '82000000-0000-4000-8000-000000000010'::uuid,
        'intern', 'pending', $1, 1, $1, $1
    )`, createdAt)
	assertPostgreSQLCode(t, err, "23514", "unsupported Workforce relationship")

	_, err = database.Exec(ctx, `INSERT INTO workforce.members (
        id, identity_user_id, relationship_kind, status, status_changed_at,
        version, created_at, updated_at
    ) VALUES (
        '81000000-0000-4000-8000-000000000011'::uuid,
        '82000000-0000-4000-8000-000000000011'::uuid,
        'employee', 'active', $1, 1, $1, $1
    )`, createdAt)
	assertPostgreSQLCode(t, err, "23514", "active Workforce member without activation")

	_, err = database.Exec(ctx, `INSERT INTO workforce.members (
        id, identity_user_id, relationship_kind, status, status_changed_at,
        version, created_at, updated_at
    ) VALUES (
        '81000000-0000-4000-8000-000000000012'::uuid,
        $1::uuid, 'contractor', 'pending', $2, 1, $2, $2
    )`, testWorkforceUserID, createdAt)
	assertPostgreSQLCode(t, err, "23505", "duplicate current Workforce member")

	endedAt := createdAt.Add(time.Hour)
	if _, err := database.Exec(ctx, `UPDATE workforce.members
        SET status='ended', status_changed_at=$2, ended_at=$2,
            version=version+1, updated_at=$2
        WHERE id=$1::uuid`, testWorkforceMemberID, endedAt); err != nil {
		t.Fatalf("end pending Workforce member: %v", err)
	}
	if _, err := database.Exec(ctx, `INSERT INTO workforce.members (
        id, identity_user_id, relationship_kind, status, status_changed_at,
        version, created_at, updated_at
    ) VALUES ($1::uuid, $2::uuid, 'contractor', 'pending', $3, 1, $3, $3)`,
		testWorkforceReplacementID,
		testWorkforceUserID,
		endedAt,
	); err != nil {
		t.Fatalf("insert replacement current Workforce member: %v", err)
	}

	activatedAt := createdAt.Add(2 * time.Hour)
	if _, err := database.Exec(ctx, `INSERT INTO workforce.members (
        id, identity_user_id, relationship_kind, status, status_changed_at,
        activated_at, version, created_at, updated_at
    ) VALUES ($1::uuid, $2::uuid, 'employee', 'active', $3, $3, 1, $3, $3)`,
		testWorkforceActiveMemberID,
		testWorkforceActiveUserID,
		activatedAt,
	); err != nil {
		t.Fatalf("insert active Workforce member: %v", err)
	}

	startsAt := activatedAt.Add(time.Hour)
	scheduledEndsAt := startsAt.Add(30 * 24 * time.Hour)
	if _, err := database.Exec(ctx, `INSERT INTO workforce.arm_memberships (
        id, member_id, arm, status, starts_at, scheduled_ends_at,
        version, created_at, updated_at
    ) VALUES ($1::uuid, $2::uuid, 'academy', 'active', $3, $4, 1, $5, $5)`,
		testWorkforceMembershipID,
		testWorkforceActiveMemberID,
		startsAt,
		scheduledEndsAt,
		activatedAt,
	); err != nil {
		t.Fatalf("insert Workforce arm membership: %v", err)
	}

	_, err = database.Exec(ctx, `INSERT INTO workforce.arm_memberships (
        id, member_id, arm, status, starts_at,
        version, created_at, updated_at
    ) VALUES (
        '83000000-0000-4000-8000-000000000002'::uuid,
        $1::uuid, 'academy', 'active', $2, 1, $3, $3
    )`, testWorkforceActiveMemberID, startsAt.Add(time.Hour), activatedAt)
	assertPostgreSQLCode(t, err, "23P01", "overlapping Workforce arm membership")

	if _, err := database.Exec(ctx, `INSERT INTO workforce.arm_memberships (
        id, member_id, arm, status, starts_at, scheduled_ends_at,
        version, created_at, updated_at
    ) VALUES (
        '83000000-0000-4000-8000-000000000003'::uuid,
        $1::uuid, 'consulting', 'active', $2, $3, 1, $4, $4
    )`, testWorkforceActiveMemberID, startsAt, scheduledEndsAt, activatedAt); err != nil {
		t.Fatalf("insert concurrent different-arm membership: %v", err)
	}

	if _, err := database.Exec(ctx, `INSERT INTO workforce.arm_memberships (
        id, member_id, arm, status, starts_at,
        version, created_at, updated_at
    ) VALUES (
        '83000000-0000-4000-8000-000000000004'::uuid,
        $1::uuid, 'academy', 'active', $2, 1, $3, $3
    )`, testWorkforceActiveMemberID, scheduledEndsAt, activatedAt); err != nil {
		t.Fatalf("insert boundary-adjacent arm membership: %v", err)
	}

	futureStart := startsAt.Add(90 * 24 * time.Hour)
	if _, err := database.Exec(ctx, `INSERT INTO workforce.arm_memberships (
        id, member_id, arm, status, starts_at,
        version, created_at, updated_at
    ) VALUES (
        '83000000-0000-4000-8000-000000000005'::uuid,
        $1::uuid, 'staffing', 'active', $2, 1, $3, $3
    )`, testWorkforceActiveMemberID, futureStart, activatedAt); err != nil {
		t.Fatalf("insert future Workforce arm membership: %v", err)
	}
	cancelledAt := activatedAt.Add(time.Minute)
	if _, err := database.Exec(ctx, `UPDATE workforce.arm_memberships
        SET status='ended', ended_at=$2, version=version+1, updated_at=$2
        WHERE id='83000000-0000-4000-8000-000000000005'::uuid
          AND member_id=$1::uuid`, testWorkforceActiveMemberID, cancelledAt); err != nil {
		t.Fatalf("cancel future Workforce arm membership: %v", err)
	}

	_, err = database.Exec(ctx, `INSERT INTO workforce.arm_memberships (
        id, member_id, arm, status, starts_at, scheduled_ends_at,
        version, created_at, updated_at
    ) VALUES (
        '83000000-0000-4000-8000-000000000006'::uuid,
        $1::uuid, 'contracting', 'active', $2, $2, 1, $3, $3
    )`, testWorkforceActiveMemberID, startsAt, activatedAt)
	assertPostgreSQLCode(t, err, "23514", "non-positive Workforce membership interval")

	_, err = database.Exec(ctx, `DELETE FROM workforce.arm_memberships
        WHERE id=$1::uuid`, testWorkforceMembershipID)
	assertPostgreSQLCode(t, err, "23514", "delete Workforce arm history")

	_, err = database.Exec(ctx, `DELETE FROM workforce.members
        WHERE id=$1::uuid`, testWorkforceActiveMemberID)
	assertPostgreSQLCode(t, err, "23514", "delete Workforce member history")
}
