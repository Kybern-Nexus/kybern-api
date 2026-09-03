package migration_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"
)

func assertWorkforceStaffAccessStorage(
	t *testing.T,
	ctx context.Context,
	database *pgx.Conn,
	want bool,
) {
	t.Helper()
	var table, assignmentIndex, userIndex, permissionIndex bool
	var rolesTable, permissionsTable bool
	var workforceRole, invitePermission, managePermission bool
	if err := database.QueryRow(ctx, `SELECT
        to_regclass('auth.staff_application_access_grants') IS NOT NULL,
        to_regclass('auth.uq_staff_application_access_active_user_permission') IS NOT NULL,
        to_regclass('auth.idx_staff_application_access_user_status') IS NOT NULL,
        to_regclass('auth.idx_staff_application_access_permission_status') IS NOT NULL,
		to_regclass('auth.roles') IS NOT NULL,
		to_regclass('auth.permissions') IS NOT NULL`,
	).Scan(
		&table, &assignmentIndex, &userIndex, &permissionIndex,
		&rolesTable, &permissionsTable,
	); err != nil {
		t.Fatalf("query Workforce staff-access storage: %v", err)
	}
	if rolesTable && permissionsTable {
		if err := database.QueryRow(ctx, `SELECT
            EXISTS (SELECT 1 FROM auth.roles WHERE role_key='workforce.member'),
            EXISTS (SELECT 1 FROM auth.permissions WHERE permission_key='workforce.member.invite'),
            EXISTS (SELECT 1 FROM auth.permissions WHERE permission_key='workforce.application_access.manage')`,
		).Scan(&workforceRole, &invitePermission, &managePermission); err != nil {
			t.Fatalf("query Workforce staff-access catalogue: %v", err)
		}
	}
	for index, value := range []bool{
		table, assignmentIndex, userIndex, permissionIndex,
		workforceRole, invitePermission, managePermission,
	} {
		if value != want {
			t.Fatalf("Workforce staff-access item %d exists = %t, want %t", index, value, want)
		}
	}
}

func assertWorkforceGatewayPermissions(t *testing.T, ctx context.Context, database *pgx.Conn, want bool) {
	t.Helper()
	var permissionsTable bool
	if err := database.QueryRow(ctx, `SELECT to_regclass('auth.permissions') IS NOT NULL`).Scan(&permissionsTable); err != nil {
		t.Fatalf("query Identity permission table presence: %v", err)
	}
	var count int
	if permissionsTable {
		if err := database.QueryRow(ctx, `SELECT COUNT(*) FROM auth.permissions WHERE permission_key IN (
			'workforce.member.read','workforce.member.manage','workforce.arm_membership.manage'
		)`).Scan(&count); err != nil {
			t.Fatalf("query Workforce Gateway permissions: %v", err)
		}
	}
	wantCount := 0
	if want {
		wantCount = 3
	}
	if count != wantCount {
		t.Fatalf("Workforce Gateway permission count = %d, want %d", count, wantCount)
	}
}

func seedWorkforceStaffAccessRollbackData(t *testing.T, ctx context.Context, database *pgx.Conn) {
	t.Helper()
	if _, err := database.Exec(ctx, `
		INSERT INTO auth.users (id,email,normalized_email,status,status_changed_at,email_verified_at,created_at,updated_at)
		VALUES
			('32100000-0000-4000-8000-000000000001','rollback-admin@example.com','rollback-admin@example.com','active',NOW(),NOW(),NOW(),NOW()),
			('32100000-0000-4000-8000-000000000002','rollback-staff@example.com','rollback-staff@example.com','active',NOW(),NOW(),NOW(),NOW());
		INSERT INTO auth.roles (id,role_key,name,description,system,created_at,updated_at)
		VALUES ('32100000-0000-4000-8000-000000000003','ops.rollback.operator','Rollback operator','Unrelated product role retained by rollback.',FALSE,NOW(),NOW());
		INSERT INTO auth.permissions (id,permission_key,name,description,created_at,updated_at)
		VALUES ('32100000-0000-4000-8000-000000000004','ops.rollback.access','Rollback access','Unrelated product permission retained by rollback.',NOW(),NOW());
		INSERT INTO auth.role_permissions (role_id,permission_id,granted_at)
		VALUES ('32100000-0000-4000-8000-000000000003','32100000-0000-4000-8000-000000000004',NOW());
		INSERT INTO auth.role_assignments (id,user_id,role_id,granted_by,granted_at)
		VALUES
			('32100000-0000-4000-8000-000000000005','32100000-0000-4000-8000-000000000002','32000000-0000-4000-8000-000000000001','32100000-0000-4000-8000-000000000001',NOW()),
			('32100000-0000-4000-8000-000000000006','32100000-0000-4000-8000-000000000002','32100000-0000-4000-8000-000000000003','32100000-0000-4000-8000-000000000001',NOW());
		INSERT INTO auth.staff_application_access_grants (
			id,user_id,role_id,permission_id,role_assignment_id,status,granted_by,
			granted_at,version,created_at,updated_at
		) VALUES (
			'32100000-0000-4000-8000-000000000007','32100000-0000-4000-8000-000000000002',
			'32100000-0000-4000-8000-000000000003','32100000-0000-4000-8000-000000000004',
			'32100000-0000-4000-8000-000000000006','active','32100000-0000-4000-8000-000000000001',
			NOW(),1,NOW(),NOW()
		);
		INSERT INTO auth.one_time_secrets (
			id,user_id,purpose,secret_digest,status,expires_at,created_at,updated_at
		) VALUES (
			'32100000-0000-4000-8000-000000000008','32100000-0000-4000-8000-000000000002',
			'invitation',decode(repeat('ab',32),'hex'),'active',NOW()+INTERVAL '1 day',NOW(),NOW()
		);
		INSERT INTO auth.invitations (one_time_secret_id,one_time_secret_purpose,role_id,invited_by,created_at)
		VALUES (
			'32100000-0000-4000-8000-000000000008','invitation','32000000-0000-4000-8000-000000000001',
			'32100000-0000-4000-8000-000000000001',NOW()
		);`); err != nil {
		t.Fatalf("seed Workforce staff-access rollback data: %v", err)
	}
}

func assertWorkforceStaffAccessRollbackData(t *testing.T, ctx context.Context, database *pgx.Conn) {
	t.Helper()
	var ownedAssignments, ownedInvitations, ownedSecrets int
	var retainedUsers, retainedRoles, retainedPermissions int
	if err := database.QueryRow(ctx, `SELECT
		(SELECT COUNT(*) FROM auth.role_assignments WHERE id IN (
			'32100000-0000-4000-8000-000000000005','32100000-0000-4000-8000-000000000006'
		)),
		(SELECT COUNT(*) FROM auth.invitations WHERE one_time_secret_id='32100000-0000-4000-8000-000000000008'),
		(SELECT COUNT(*) FROM auth.one_time_secrets WHERE id='32100000-0000-4000-8000-000000000008'),
		(SELECT COUNT(*) FROM auth.users WHERE id IN (
			'32100000-0000-4000-8000-000000000001','32100000-0000-4000-8000-000000000002'
		)),
		(SELECT COUNT(*) FROM auth.roles WHERE role_key='ops.rollback.operator'),
		(SELECT COUNT(*) FROM auth.permissions WHERE permission_key='ops.rollback.access')`,
	).Scan(
		&ownedAssignments, &ownedInvitations, &ownedSecrets,
		&retainedUsers, &retainedRoles, &retainedPermissions,
	); err != nil {
		t.Fatalf("inspect Workforce staff-access rollback data: %v", err)
	}
	if ownedAssignments != 0 || ownedInvitations != 0 || ownedSecrets != 0 ||
		retainedUsers != 2 || retainedRoles != 1 || retainedPermissions != 1 {
		t.Fatalf(
			"Workforce rollback owned/retained state = assignments %d invitations %d secrets %d users %d roles %d permissions %d",
			ownedAssignments, ownedInvitations, ownedSecrets,
			retainedUsers, retainedRoles, retainedPermissions,
		)
	}
}
