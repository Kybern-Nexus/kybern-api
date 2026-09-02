package migration_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestWorkforceArmMembershipOverlapAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(
		t,
		integration.WithMigrations(migrations.Files),
	)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	firstConnection, err := pgx.Connect(ctx, testDatabase.URL())
	if err != nil {
		t.Fatalf("connect first Workforce session: %v", err)
	}
	t.Cleanup(func() { _ = firstConnection.Close(context.Background()) })
	secondConnection, err := pgx.Connect(ctx, testDatabase.URL())
	if err != nil {
		t.Fatalf("connect second Workforce session: %v", err)
	}
	t.Cleanup(func() { _ = secondConnection.Close(context.Background()) })

	createdAt := time.Date(2026, time.September, 2, 12, 0, 0, 0, time.UTC)
	if _, err := firstConnection.Exec(ctx, `INSERT INTO workforce.members (
        id, identity_user_id, relationship_kind, status, status_changed_at,
        activated_at, version, created_at, updated_at
    ) VALUES (
        '84000000-0000-4000-8000-000000000001'::uuid,
        '85000000-0000-4000-8000-000000000001'::uuid,
        'contractor', 'active', $1, $1, 1, $1, $1
    )`, createdAt); err != nil {
		t.Fatalf("insert concurrent Workforce member: %v", err)
	}

	first, err := firstConnection.Begin(ctx)
	if err != nil {
		t.Fatalf("begin first Workforce transaction: %v", err)
	}
	defer func() { _ = first.Rollback(context.Background()) }()
	second, err := secondConnection.Begin(ctx)
	if err != nil {
		t.Fatalf("begin second Workforce transaction: %v", err)
	}
	defer func() { _ = second.Rollback(context.Background()) }()

	startsAt := createdAt.Add(time.Hour)
	endsAt := startsAt.Add(24 * time.Hour)
	if _, err := first.Exec(ctx, `INSERT INTO workforce.arm_memberships (
        id, member_id, arm, status, starts_at, scheduled_ends_at,
        version, created_at, updated_at
    ) VALUES (
        '86000000-0000-4000-8000-000000000001'::uuid,
        '84000000-0000-4000-8000-000000000001'::uuid,
        'consulting', 'active', $1, $2, 1, $3, $3
    )`, startsAt, endsAt, createdAt); err != nil {
		t.Fatalf("insert first concurrent arm membership: %v", err)
	}

	secondResult := make(chan error, 1)
	go func() {
		_, execErr := second.Exec(ctx, `INSERT INTO workforce.arm_memberships (
            id, member_id, arm, status, starts_at, scheduled_ends_at,
            version, created_at, updated_at
        ) VALUES (
            '86000000-0000-4000-8000-000000000002'::uuid,
            '84000000-0000-4000-8000-000000000001'::uuid,
            'consulting', 'active', $1, $2, 1, $3, $3
        )`, startsAt.Add(time.Hour), endsAt.Add(time.Hour), createdAt)
		secondResult <- execErr
	}()

	select {
	case execErr := <-secondResult:
		t.Fatalf("overlapping insert completed before owning member lock released: %v", execErr)
	case <-time.After(200 * time.Millisecond):
	}

	if err := first.Commit(ctx); err != nil {
		t.Fatalf("commit first Workforce transaction: %v", err)
	}
	select {
	case execErr := <-secondResult:
		var postgresError *pgconn.PgError
		if !errors.As(execErr, &postgresError) || postgresError.Code != "23P01" {
			t.Fatalf("overlapping concurrent insert error = %v, want PostgreSQL 23P01", execErr)
		}
	case <-ctx.Done():
		t.Fatalf("wait for overlapping Workforce insert: %v", ctx.Err())
	}
	if err := second.Rollback(ctx); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
		t.Fatalf("rollback rejected Workforce transaction: %v", err)
	}

	var membershipCount int
	if err := firstConnection.QueryRow(ctx, `SELECT COUNT(*)
        FROM workforce.arm_memberships
        WHERE member_id='84000000-0000-4000-8000-000000000001'::uuid
          AND arm='consulting'`).Scan(&membershipCount); err != nil {
		t.Fatalf("count committed Workforce memberships: %v", err)
	}
	if membershipCount != 1 {
		t.Fatalf("committed overlapping Workforce memberships = %d, want 1", membershipCount)
	}
}
