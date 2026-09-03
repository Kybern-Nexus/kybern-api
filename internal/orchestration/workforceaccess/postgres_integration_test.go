package workforceaccess_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/workforceaccess"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/internal/workforce"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

const (
	staffAdminUserID       identity.UserID           = "91000000-0000-4000-8000-000000000001"
	staffAdminMemberID     workforce.MemberID        = "92000000-0000-4000-8000-000000000001"
	staffAdminRoleID       identity.RoleID           = "93000000-0000-4000-8000-000000000001"
	staffAdminAssignmentID identity.RoleAssignmentID = "94000000-0000-4000-8000-000000000001"
	staffProductRoleID     identity.RoleID           = "95000000-0000-4000-8000-000000000001"
	staffOtherRoleID       identity.RoleID           = "95000000-0000-4000-8000-000000000002"
	staffProductPermID     identity.PermissionID     = "96000000-0000-4000-8000-000000000001"
)

func TestWorkforceAccessLifecycleAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	pool := testDatabase.OpenPool(t)
	now := time.Now().UTC().Add(-time.Minute).Truncate(time.Microsecond)
	setupStaffAccessAdministrator(t, ctx, pool, now)
	setupInternalProductAuthorization(t, ctx, pool, now)

	service, err := workforceaccess.NewPostgreSQLService(pool)
	if err != nil {
		t.Fatalf("create Workforce access service: %v", err)
	}
	invitation := issueAndReissueStaffInvitation(t, ctx, service)
	accepted := acceptStaffInvitationWithReplay(t, ctx, service, invitation)
	assertProductAccessLifecycle(t, ctx, pool, service, accepted)
	assertStaffAccessAuditEvidence(t, ctx, pool)
}

func setupStaffAccessAdministrator(
	t *testing.T,
	ctx context.Context,
	pool *database.Pool,
	createdAt time.Time,
) {
	t.Helper()
	users := identity.NewUserRepository(pool)
	user, err := identity.NewUser(staffAdminUserID, "workforce-admin@example.com", createdAt)
	if err != nil {
		t.Fatal(err)
	}
	user, err = users.Create(ctx, user)
	if err != nil {
		t.Fatalf("create Workforce administrator: %v", err)
	}
	activatedAt := createdAt.Add(time.Second)
	user.Status = identity.UserStatusActive
	user.StatusChangedAt = activatedAt
	user.EmailVerifiedAt = &activatedAt
	user.UpdatedAt = activatedAt
	if _, err := users.Update(ctx, user, createdAt); err != nil {
		t.Fatalf("activate Workforce administrator: %v", err)
	}

	workforceStore := workforce.NewPostgreSQLStore(pool)
	member, err := workforce.NewMember(
		staffAdminMemberID, workforce.UserID(staffAdminUserID),
		workforce.RelationshipEmployee, createdAt,
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := workforceStore.CreateMember(ctx, member, workforce.UserID(staffAdminUserID)); err != nil {
		t.Fatalf("create administrator Workforce member: %v", err)
	}
	if _, err := workforceStore.TransitionMember(
		ctx, member.ID, member.Version, workforce.MemberStatusActive, activatedAt, workforce.UserID(staffAdminUserID),
	); err != nil {
		t.Fatalf("activate administrator Workforce member: %v", err)
	}

	authorization := identity.NewAuthorizationRepository(pool)
	role := identity.Role{
		ID: staffAdminRoleID, Key: "workforce.administrator", Name: "Workforce administrator",
		Description: "Administers workforce invitations and coarse application access.",
		System:      true, CreatedAt: createdAt, UpdatedAt: createdAt,
	}
	if _, err := authorization.CreateRole(ctx, role); err != nil {
		t.Fatalf("create Workforce administrator role: %v", err)
	}
	for _, key := range []string{
		identity.PermissionInviteWorkforceMember,
		identity.PermissionManageStaffApplicationAccess,
		workforceaccess.PermissionReadMembers,
		workforceaccess.PermissionManageMembers,
		workforceaccess.PermissionManageArmMemberships,
	} {
		permission, err := authorization.FindPermissionByKey(ctx, key)
		if err != nil {
			t.Fatalf("find Workforce permission %q: %v", key, err)
		}
		if _, err := authorization.GrantPermission(ctx, identity.RolePermission{
			RoleID: role.ID, PermissionID: permission.ID, GrantedAt: createdAt,
		}); err != nil {
			t.Fatalf("grant Workforce administrator permission %q: %v", key, err)
		}
	}
	if _, err := authorization.AssignRole(ctx, identity.RoleAssignment{
		ID: staffAdminAssignmentID, UserID: staffAdminUserID,
		RoleID: role.ID, GrantedAt: createdAt,
	}); err != nil {
		t.Fatalf("assign Workforce administrator role: %v", err)
	}
}

func setupInternalProductAuthorization(
	t *testing.T,
	ctx context.Context,
	pool *database.Pool,
	createdAt time.Time,
) {
	t.Helper()
	authorization := identity.NewAuthorizationRepository(pool)
	permission := identity.Permission{
		ID: staffProductPermID, Key: "ops.console.access", Name: "Access operations console",
		Description: "Enters an independently deployed internal operations console.",
		CreatedAt:   createdAt, UpdatedAt: createdAt,
	}
	if _, err := authorization.CreatePermission(ctx, permission); err != nil {
		t.Fatalf("create product access permission: %v", err)
	}
	for _, role := range []identity.Role{
		{ID: staffProductRoleID, Key: "ops.console.operator", Name: "Operations console operator", Description: "Uses the internal operations console.", CreatedAt: createdAt, UpdatedAt: createdAt},
		{ID: staffOtherRoleID, Key: "ops.console.reviewer", Name: "Operations console reviewer", Description: "Reviews internal operations work.", CreatedAt: createdAt, UpdatedAt: createdAt},
	} {
		if _, err := authorization.CreateRole(ctx, role); err != nil {
			t.Fatalf("create product role %q: %v", role.Key, err)
		}
		if _, err := authorization.GrantPermission(ctx, identity.RolePermission{
			RoleID: role.ID, PermissionID: permission.ID, GrantedAt: createdAt,
		}); err != nil {
			t.Fatalf("grant product permission to %q: %v", role.Key, err)
		}
	}
}

func issueAndReissueStaffInvitation(
	t *testing.T,
	ctx context.Context,
	service *workforceaccess.Service,
) workforceaccess.StaffInvitation {
	t.Helper()
	input := workforceaccess.InviteStaffInput{
		ActorID: staffAdminUserID, Email: " Engineer@Example.com ",
		Relationship: workforce.RelationshipContractor,
	}
	first, err := service.InviteStaff(ctx, input)
	if err != nil {
		t.Fatalf("issue staff invitation: %v", err)
	}
	second, err := service.InviteStaff(ctx, input)
	if err != nil {
		t.Fatalf("reissue staff invitation: %v", err)
	}
	if first.Identity.User.ID != second.Identity.User.ID ||
		first.Member.ID != second.Member.ID || first.Identity.Secret.ID == second.Identity.Secret.ID {
		t.Fatalf("reissued invitation identities = first %+v second %+v", first, second)
	}
	if second.Identity.Role.Key != identity.PrivilegedRoleWorkforceMember ||
		second.Member.Status != workforce.MemberStatusPending {
		t.Fatalf("staff invitation = %+v", second)
	}
	if _, err := service.AcceptStaffInvitation(ctx, workforceaccess.AcceptStaffInvitationInput{
		Token: first.Identity.Token.Encoded(), Password: []byte("cobalt-river-planet-41"),
	}); !errors.Is(err, workforceaccess.ErrInvalidInvitation) {
		t.Fatalf("superseded staff invitation error = %v", err)
	}
	return second
}

func acceptStaffInvitationWithReplay(
	t *testing.T,
	ctx context.Context,
	service *workforceaccess.Service,
	invitation workforceaccess.StaffInvitation,
) workforceaccess.AcceptedStaffInvitation {
	t.Helper()
	input := workforceaccess.AcceptStaffInvitationInput{
		Token:    invitation.Identity.Token.Encoded(),
		Password: []byte("cobalt-river-planet-41"),
	}
	accepted, err := service.AcceptStaffInvitation(ctx, input)
	if err != nil {
		t.Fatalf("accept staff invitation: %v", err)
	}
	if accepted.Member.Status != workforce.MemberStatusActive || accepted.User.ID != invitation.Identity.User.ID {
		t.Fatalf("accepted staff invitation = %+v", accepted)
	}
	replayed, err := service.AcceptStaffInvitation(ctx, input)
	if err != nil || !replayed.Replayed || replayed.Member.ID != accepted.Member.ID {
		t.Fatalf("replay accepted staff invitation/error = %+v/%v", replayed, err)
	}
	return accepted
}

func assertProductAccessLifecycle(
	t *testing.T,
	ctx context.Context,
	pool *database.Pool,
	service *workforceaccess.Service,
	accepted workforceaccess.AcceptedStaffInvitation,
) {
	t.Helper()
	allowed, err := service.AllowsApplicationAccess(ctx, accepted.User.ID, "ops.console.access")
	if err != nil || allowed {
		t.Fatalf("access before explicit grant = %t/%v", allowed, err)
	}
	grantInput := workforceaccess.GrantApplicationAccessInput{
		ActorID: staffAdminUserID, MemberID: accepted.Member.ID,
		RoleKey: "ops.console.operator", PermissionKey: "ops.console.access",
	}
	start := make(chan struct{})
	results := make(chan identity.StaffApplicationAccessResult, 4)
	errorsFound := make(chan error, 4)
	var workers sync.WaitGroup
	for range 4 {
		workers.Add(1)
		go func() {
			defer workers.Done()
			<-start
			result, grantErr := service.GrantApplicationAccess(ctx, grantInput)
			results <- result
			errorsFound <- grantErr
		}()
	}
	close(start)
	workers.Wait()
	close(results)
	close(errorsFound)
	for grantErr := range errorsFound {
		if grantErr != nil {
			t.Fatalf("concurrent application grant: %v", grantErr)
		}
	}
	var grantID identity.StaffApplicationAccessGrantID
	var createdCount, replayedCount int
	for result := range results {
		if grantID == "" {
			grantID = result.Grant.ID
		} else if result.Grant.ID != grantID {
			t.Fatalf("concurrent grant returned duplicate IDs: %s and %s", grantID, result.Grant.ID)
		}
		if result.Replayed {
			replayedCount++
		} else {
			createdCount++
		}
	}
	if createdCount != 1 || replayedCount != 3 {
		t.Fatalf("concurrent grant outcomes = created:%d replayed:%d", createdCount, replayedCount)
	}
	activeStatus := identity.StaffApplicationAccessActive
	page, err := service.ListApplicationAccess(ctx, workforceaccess.ListApplicationAccessInput{
		ActorID: staffAdminUserID, MemberID: accepted.Member.ID,
		Status: &activeStatus, Limit: 20,
	})
	if err != nil || page.Total != 1 || len(page.Items) != 1 ||
		page.Items[0].RoleKey != "ops.console.operator" ||
		page.Items[0].PermissionKey != "ops.console.access" {
		t.Fatalf("active application-access page/error = %+v/%v", page, err)
	}
	conflicting := grantInput
	conflicting.RoleKey = "ops.console.reviewer"
	if _, err := service.GrantApplicationAccess(ctx, conflicting); !errors.Is(err, workforceaccess.ErrConflict) {
		t.Fatalf("conflicting product role error = %v", err)
	}

	authentication, err := identity.NewPostgreSQLAuthenticationService(pool, identity.DefaultAuthenticationConfig())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := authentication.ChangeFirstLoginPassword(ctx, identity.FirstLoginPasswordChangeInput{
		UserID: accepted.User.ID, CurrentPassword: []byte("cobalt-river-planet-41"),
		NewPassword: []byte("violet-harbor-compass-82"),
	}); err != nil {
		t.Fatalf("complete staff first-login password change: %v", err)
	}
	allowed, err = service.AllowsApplicationAccess(ctx, accepted.User.ID, "ops.console.access")
	if err != nil || !allowed {
		t.Fatalf("access after active Workforce plus grant = %t/%v", allowed, err)
	}

	student, err := identity.NewPostgreSQLStudentProvisioningService(pool)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := student.ProvisionStudent(ctx, identity.ProvisionStudentInput{
		UserID: accepted.User.ID, CausationID: "97000000-0000-4000-8000-000000000001",
	}); err != nil {
		t.Fatalf("provision unrelated student role: %v", err)
	}

	suspended, err := service.SuspendMember(ctx, workforceaccess.ChangeMemberAuthorityInput{
		ActorID: staffAdminUserID, MemberID: accepted.Member.ID,
		ExpectedVersion: accepted.Member.Version,
	})
	if err != nil || len(suspended.RevokedGrants) != 1 {
		t.Fatalf("suspend member authority/error = %+v/%v", suspended, err)
	}
	allowed, err = service.AllowsApplicationAccess(ctx, accepted.User.ID, "ops.console.access")
	if err != nil || allowed {
		t.Fatalf("access after suspension = %t/%v", allowed, err)
	}
	if _, err := service.GrantApplicationAccess(ctx, grantInput); !errors.Is(err, workforceaccess.ErrInactiveMember) {
		t.Fatalf("grant to suspended member error = %v", err)
	}

	lifecycle, err := workforce.NewPostgreSQLService(pool)
	if err != nil {
		t.Fatal(err)
	}
	reactivated, err := lifecycle.Reactivate(ctx, workforce.ChangeMemberStatusInput{
		MemberID: accepted.Member.ID, ExpectedVersion: suspended.Transition.Member.Version,
		ActorID: workforce.UserID(staffAdminUserID),
	})
	if err != nil {
		t.Fatalf("reactivate Workforce member: %v", err)
	}
	grantInput.MemberID = reactivated.Member.ID
	restored, err := service.GrantApplicationAccess(ctx, grantInput)
	if err != nil {
		t.Fatalf("grant independently after reactivation: %v", err)
	}
	offboarded, err := service.OffboardMember(ctx, workforceaccess.ChangeMemberAuthorityInput{
		ActorID: staffAdminUserID, MemberID: reactivated.Member.ID,
		ExpectedVersion: reactivated.Member.Version,
	})
	if err != nil || len(offboarded.RevokedGrants) != 1 ||
		offboarded.RevokedGrants[0].ID != restored.Grant.ID {
		t.Fatalf("offboard member authority/error = %+v/%v", offboarded, err)
	}
	allowed, err = service.AllowsApplicationAccess(ctx, accepted.User.ID, "ops.console.access")
	if err != nil || allowed {
		t.Fatalf("access after offboarding = %t/%v", allowed, err)
	}

	var identityStatus string
	var activeStudentAssignments, activeProductAssignments int
	if err := pool.QueryRow(ctx, `SELECT
		(SELECT status FROM auth.users WHERE id=$1::uuid),
		(SELECT COUNT(*) FROM auth.role_assignments AS ra JOIN auth.roles AS r ON r.id=ra.role_id
		 WHERE ra.user_id=$1::uuid AND r.role_key='academy.student' AND ra.revoked_at IS NULL),
		(SELECT COUNT(*) FROM auth.staff_application_access_grants
		 WHERE user_id=$1::uuid AND status='active')`, accepted.User.ID).Scan(
		&identityStatus, &activeStudentAssignments, &activeProductAssignments,
	); err != nil {
		t.Fatalf("inspect offboarded Identity state: %v", err)
	}
	if identityStatus != "active" || activeStudentAssignments != 1 || activeProductAssignments != 0 {
		t.Fatalf("offboarded Identity/student/product state = %s/%d/%d", identityStatus, activeStudentAssignments, activeProductAssignments)
	}
	page, err = service.ListApplicationAccess(ctx, workforceaccess.ListApplicationAccessInput{
		ActorID: staffAdminUserID, MemberID: accepted.Member.ID, Limit: 20,
	})
	if err != nil || page.Total != 2 || len(page.Items) != 2 {
		t.Fatalf("historical application-access page/error = %+v/%v", page, err)
	}
	for _, item := range page.Items {
		if item.Grant.Status != identity.StaffApplicationAccessRevoked ||
			item.RoleKey != "ops.console.operator" || item.PermissionKey != "ops.console.access" {
			t.Fatalf("historical application-access item = %+v", item)
		}
	}
}

func assertStaffAccessAuditEvidence(t *testing.T, ctx context.Context, pool *database.Pool) {
	t.Helper()
	rows, err := pool.Query(ctx, `SELECT payload::text FROM shared.outbox_events
		WHERE event_type=$1 AND payload->>'operation' IN (
			'invitation_issue','invitation_revoke','invitation_accept',
			'staff_access_grant','staff_access_revoke'
		)`, identity.SecurityAuditEventType)
	if err != nil {
		t.Fatalf("query staff-access audit evidence: %v", err)
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var payload string
		if err := rows.Scan(&payload); err != nil {
			t.Fatal(err)
		}
		count++
		for _, forbidden := range []string{
			"engineer@example.com", "workforce-admin@example.com",
			"cobalt-river-planet-41", "violet-harbor-compass-82",
		} {
			if strings.Contains(strings.ToLower(payload), forbidden) {
				t.Fatalf("staff audit payload contains sensitive value %q: %s", forbidden, payload)
			}
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if count < 8 {
		t.Fatalf("staff-access audit event count = %d, want at least 8", count)
	}
	rows, err = pool.Query(ctx, `SELECT payload::text FROM shared.outbox_events
		WHERE event_type='identity.user.role_changed.v1'
		AND payload->>'roleId'=$1`, staffProductRoleID)
	if err != nil {
		t.Fatalf("query staff product-access events: %v", err)
	}
	defer rows.Close()
	accessEventCount := 0
	for rows.Next() {
		var payload string
		if err := rows.Scan(&payload); err != nil {
			t.Fatal(err)
		}
		accessEventCount++
		lower := strings.ToLower(payload)
		for _, forbidden := range []string{"email", "password", "credential", "session", "token", "secret"} {
			if strings.Contains(lower, forbidden) {
				t.Fatalf("staff product-access event contains forbidden field %q: %s", forbidden, payload)
			}
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if accessEventCount != 4 {
		t.Fatalf("staff product-access role-change event count = %d, want 4", accessEventCount)
	}
	var cmpCatalogueEntries int
	if err := pool.QueryRow(ctx, `SELECT
		(SELECT COUNT(*) FROM auth.roles WHERE role_key LIKE 'cmp.%') +
		(SELECT COUNT(*) FROM auth.permissions WHERE permission_key LIKE 'cmp.%')`).Scan(&cmpCatalogueEntries); err != nil {
		t.Fatal(err)
	}
	if cmpCatalogueEntries != 0 {
		t.Fatalf("CMP-specific Identity catalogue entries = %d, want 0", cmpCatalogueEntries)
	}
}
