package identity_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
	"github.com/jackc/pgx/v5"
)

const (
	invitationInviterID        identity.UserID           = "81111111-1111-4111-8111-111111111111"
	invitationOwnerRoleID      identity.RoleID           = "82222222-2222-4222-8222-222222222222"
	invitationAdminRoleID      identity.RoleID           = "83333333-3333-4333-8333-333333333333"
	invitationInstructorRoleID identity.RoleID           = "84444444-4444-4444-8444-444444444444"
	inviteAdminPermissionID    identity.PermissionID     = "85555555-5555-4555-8555-555555555555"
	inviteInstructorPermID     identity.PermissionID     = "86666666-6666-4666-8666-666666666666"
	instructorCapabilityID     identity.PermissionID     = "87777777-7777-4777-8777-777777777777"
	invitationOwnerAssignID    identity.RoleAssignmentID = "88888888-8888-4888-8888-888888888888"
)

func TestPrivilegedInvitationLifecycleAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(
		t, integration.WithMigrations(migrations.Files),
	)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	pool := testDatabase.OpenPool(t)
	now := time.Now().UTC().Add(-time.Minute).Truncate(time.Microsecond)

	users := identity.NewUserRepository(pool)
	authorization := identity.NewAuthorizationRepository(pool)
	inviter := createActiveAuthorizationUser(
		t, ctx, users, invitationInviterID, "owner@example.com", now,
	)
	setupInvitationAuthorization(t, ctx, authorization, inviter.ID, now)

	invitationService, err := identity.NewPostgreSQLInvitationService(
		pool, identity.DefaultInvitationConfig(),
	)
	if err != nil {
		t.Fatalf("create PostgreSQL invitation service: %v", err)
	}
	created, err := invitationService.Issue(ctx, identity.IssueInvitationInput{
		InvitedBy: inviter.ID,
		Email:     " Instructor@Example.com ",
		Target:    identity.InvitationTargetInstructor,
	})
	if err != nil {
		t.Fatalf("issue instructor invitation: %v", err)
	}
	assertInvitationStoredSafely(t, ctx, pool, created)
	pendingAdmin, err := invitationService.Issue(ctx, identity.IssueInvitationInput{InvitedBy: inviter.ID, Email: created.User.Email, Target: identity.InvitationTargetAdministrator})
	if err != nil || pendingAdmin.User.ID != created.User.ID {
		t.Fatalf("second pending role must reuse identity: %v", err)
	}
	_, err = invitationService.Issue(ctx, identity.IssueInvitationInput{InvitedBy: inviter.ID, Email: created.User.Email, Target: identity.InvitationTargetAdministrator})
	if !errors.Is(err, identity.ErrInvitationConflict) {
		t.Fatalf("duplicate pending role invitation: %v", err)
	}
	if err := invitationService.Revoke(ctx, identity.RevokeInvitationInput{RevokedBy: inviter.ID, InvitationID: pendingAdmin.Secret.ID, Reason: "test_cancelled"}); err != nil {
		t.Fatal(err)
	}

	initialPassword := []byte("temporary-copper-harbor-91")
	accepted := acceptInvitationConcurrently(
		t, ctx, invitationService, created.Token.Encoded(), initialPassword,
	)
	if accepted.ID != created.User.ID || !accepted.CanAuthenticate() ||
		accepted.EmailVerifiedAt == nil {
		t.Errorf("accepted invited user = %+v", accepted)
	}
	assertAcceptedInvitationState(t, ctx, pool, created, accepted)

	authentication, err := identity.NewPostgreSQLAuthenticationService(
		pool, identity.DefaultAuthenticationConfig(),
	)
	if err != nil {
		t.Fatalf("create authentication service: %v", err)
	}
	login, err := authentication.Login(ctx, identity.LoginInput{
		Email: accepted.Email, Password: initialPassword,
		ClientIP: "192.0.2.44", UserAgent: "IDN-010 integration test",
	})
	if err != nil {
		t.Fatalf("login with invitation password: %v", err)
	}
	if !login.MustChangePassword {
		t.Error("invitation login did not require a password change")
	}
	authorizationService, err := identity.NewPostgreSQLAuthorizationService(pool)
	if err != nil {
		t.Fatalf("create authorization service: %v", err)
	}
	allowed, err := authorizationService.HasPermission(
		ctx, accepted.ID, "academy.course.manage",
	)
	if err != nil {
		t.Fatalf("evaluate forced-change permission: %v", err)
	}
	if allowed {
		t.Error("forced-change user received product permission before changing password")
	}

	replacementPassword := []byte("orchid-summit-compass-57")
	changed, err := authentication.ChangeFirstLoginPassword(
		ctx,
		identity.FirstLoginPasswordChangeInput{
			UserID:          accepted.ID,
			CurrentPassword: initialPassword,
			NewPassword:     replacementPassword,
		},
	)
	if err != nil {
		t.Fatalf("change first-login password: %v", err)
	}
	if changed.Credential.MustChangeAtNextLogin || changed.RevokedSessions != 1 {
		t.Errorf("first-login password result = %+v", changed)
	}
	_, err = authentication.VerifySession(ctx, login.Session.Secret.Encoded())
	if !errors.Is(err, identity.ErrInvalidSession) {
		t.Errorf("revoked first-login session error = %v", err)
	}
	_, err = authentication.Login(ctx, identity.LoginInput{
		Email: accepted.Email, Password: initialPassword,
		ClientIP: "192.0.2.44", UserAgent: "IDN-010 old password check",
	})
	if !errors.Is(err, identity.ErrInvalidCredentials) {
		t.Errorf("old invitation password login error = %v", err)
	}
	freshLogin, err := authentication.Login(ctx, identity.LoginInput{
		Email: accepted.Email, Password: replacementPassword,
		ClientIP: "192.0.2.44", UserAgent: "IDN-010 fresh login",
	})
	if err != nil {
		t.Fatalf("login with replacement password: %v", err)
	}
	if freshLogin.MustChangePassword {
		t.Error("replacement login still requires password change")
	}
	allowed, err = authorizationService.HasPermission(
		ctx, accepted.ID, "academy.course.manage",
	)
	if err != nil || !allowed {
		t.Errorf("post-change permission = %t, %v", allowed, err)
	}

	_, err = invitationService.Accept(ctx, identity.AcceptInvitationInput{
		Token: created.Token.Encoded(), Password: replacementPassword,
	})
	if !errors.Is(err, identity.ErrInvalidInvitation) {
		t.Errorf("replayed invitation error = %v", err)
	}
	_, err = invitationService.Issue(ctx, identity.IssueInvitationInput{
		InvitedBy: inviter.ID,
		Email:     accepted.Email,
		Target:    identity.InvitationTargetInstructor,
	})
	if !errors.Is(err, identity.ErrInvitationConflict) {
		t.Errorf("duplicate invitation error = %v", err)
	}

	adminInvitation, err := invitationService.Issue(ctx, identity.IssueInvitationInput{
		InvitedBy: inviter.ID,
		Email:     "new-admin@example.com",
		Target:    identity.InvitationTargetAdministrator,
	})
	if err != nil {
		t.Fatalf("issue administrator invitation: %v", err)
	}
	if adminInvitation.Role.Key != identity.PrivilegedRoleAdministrator {
		t.Errorf("administrator invitation role = %q", adminInvitation.Role.Key)
	}
	if err := invitationService.Revoke(ctx, identity.RevokeInvitationInput{
		RevokedBy: inviter.ID, InvitationID: adminInvitation.Secret.ID,
		Reason: "invitation_cancelled",
	}); err != nil {
		t.Fatalf("revoke administrator invitation: %v", err)
	}
	_, err = invitationService.Accept(ctx, identity.AcceptInvitationInput{
		Token:    adminInvitation.Token.Encoded(),
		Password: []byte("admin-temporary-river-63"),
	})
	if !errors.Is(err, identity.ErrInvalidInvitation) {
		t.Errorf("revoked invitation acceptance error = %v", err)
	}
	_, err = invitationService.Issue(ctx, identity.IssueInvitationInput{
		InvitedBy: accepted.ID,
		Email:     "forbidden-admin@example.com",
		Target:    identity.InvitationTargetAdministrator,
	})
	if !errors.Is(err, identity.ErrInvitationForbidden) {
		t.Errorf("unauthorized administrator invitation error = %v", err)
	}
	beforeCredential, err := identity.NewCredentialRepository(pool).FindActivePasswordByUserID(ctx, accepted.ID)
	if err != nil {
		t.Fatal(err)
	}
	additional, err := invitationService.Issue(ctx, identity.IssueInvitationInput{InvitedBy: inviter.ID, Email: accepted.Email, Target: identity.InvitationTargetAdministrator})
	if err != nil {
		t.Fatalf("invite existing instructor as administrator: %v", err)
	}
	if additional.User.ID != accepted.ID {
		t.Fatal("additional role created another identity")
	}
	_, err = invitationService.Accept(ctx, identity.AcceptInvitationInput{Token: additional.Token.Encoded(), Password: []byte("malicious-password-reset-73")})
	if !errors.Is(err, identity.ErrInvalidInvitation) {
		t.Fatalf("new password must not overwrite existing credential: %v", err)
	}
	_, err = invitationService.Accept(ctx, identity.AcceptInvitationInput{Token: additional.Token.Encoded(), CurrentPassword: []byte("incorrect-current-password-73")})
	if !errors.Is(err, identity.ErrInvalidInvitation) {
		t.Fatalf("wrong existing password accepted: %v", err)
	}
	second, err := invitationService.Accept(ctx, identity.AcceptInvitationInput{Token: additional.Token.Encoded(), CurrentPassword: replacementPassword})
	if err != nil || second.ID != accepted.ID {
		t.Fatalf("accept second role: %v", err)
	}
	afterCredential, err := identity.NewCredentialRepository(pool).FindActivePasswordByUserID(ctx, accepted.ID)
	if err != nil || afterCredential.ID != beforeCredential.ID || afterCredential.PasswordHash.Encoded() != beforeCredential.PasswordHash.Encoded() || afterCredential.MustChangeAtNextLogin {
		t.Fatal("second role changed account credentials")
	}
	var roles int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM auth.role_assignments WHERE user_id=$1::uuid AND revoked_at IS NULL`, accepted.ID).Scan(&roles); err != nil || roles != 2 {
		t.Fatalf("expected two roles: %d, %v", roles, err)
	}
	_, err = invitationService.Accept(ctx, identity.AcceptInvitationInput{Token: additional.Token.Encoded(), CurrentPassword: replacementPassword})
	if !errors.Is(err, identity.ErrInvalidInvitation) {
		t.Fatalf("replayed second role invite: %v", err)
	}
	firstPending, err := invitationService.Issue(ctx, identity.IssueInvitationInput{InvitedBy: inviter.ID, Email: "dual-pending@example.test", Target: identity.InvitationTargetInstructor})
	if err != nil {
		t.Fatal(err)
	}
	secondPending, err := invitationService.Issue(ctx, identity.IssueInvitationInput{InvitedBy: inviter.ID, Email: firstPending.User.Email, Target: identity.InvitationTargetAdministrator})
	if err != nil || secondPending.User.ID != firstPending.User.ID {
		t.Fatalf("pending role identity: %v", err)
	}
	_, err = invitationService.Accept(ctx, identity.AcceptInvitationInput{Token: firstPending.Token.Encoded(), Password: initialPassword})
	if err != nil {
		t.Fatal(err)
	}
	_, err = authentication.ChangeFirstLoginPassword(ctx, identity.FirstLoginPasswordChangeInput{UserID: firstPending.User.ID, CurrentPassword: initialPassword, NewPassword: replacementPassword})
	if err != nil {
		t.Fatal(err)
	}
	_, err = invitationService.Accept(ctx, identity.AcceptInvitationInput{Token: secondPending.Token.Encoded(), CurrentPassword: replacementPassword})
	if err != nil {
		t.Fatalf("second pending invitation survives activation: %v", err)
	}
	assertInvitationSecurityEvents(t, ctx, pool)
}

func assertInvitationSecurityEvents(
	t *testing.T,
	ctx context.Context,
	pool *database.Pool,
) {
	t.Helper()
	rows, err := pool.Query(ctx, `
		SELECT payload->>'operation', payload::text
		FROM shared.outbox_events
		WHERE event_type = $1`, identity.SecurityAuditEventType)
	if err != nil {
		t.Fatalf("query invitation security events: %v", err)
	}
	defer rows.Close()
	operations := make(map[string]int)
	for rows.Next() {
		var operation, payload string
		if err := rows.Scan(&operation, &payload); err != nil {
			t.Fatalf("scan invitation security event: %v", err)
		}
		operations[operation]++
		for _, sensitive := range []string{
			"instructor@example.com", "new-admin@example.com",
			"temporary-copper-harbor-91", "orchid-summit-compass-57",
		} {
			if strings.Contains(payload, sensitive) {
				t.Errorf("invitation security payload contains %q: %s", sensitive, payload)
			}
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate invitation security events: %v", err)
	}
	for operation, minimum := range map[string]int{
		"invitation_issue": 2, "invitation_accept": 1, "invitation_revoke": 1,
		"login": 3, "first_login_password_change": 1,
	} {
		if operations[operation] < minimum {
			t.Errorf("security operation %q count = %d, want >= %d", operation, operations[operation], minimum)
		}
	}
	for _, eventType := range []string{
		"identity.user.role_changed.v1",
		"identity.user.email_verified.v1",
		"identity.password.changed.v1",
	} {
		var count int
		if err := pool.QueryRow(
			ctx, `SELECT COUNT(*) FROM shared.outbox_events WHERE event_type = $1`,
			eventType,
		).Scan(&count); err != nil || count == 0 {
			t.Errorf("domain event %q count/error = %d/%v", eventType, count, err)
		}
	}
}

func setupInvitationAuthorization(
	t *testing.T,
	ctx context.Context,
	repository *identity.AuthorizationRepository,
	inviterID identity.UserID,
	now time.Time,
) {
	t.Helper()
	if _, err := repository.FindRoleByKey(ctx, identity.PrivilegedRoleAdministrator); err != nil {
		if _, err := repository.CreateRole(ctx, identity.Role{
			ID: invitationAdminRoleID, Key: identity.PrivilegedRoleAdministrator, Name: "Platform administrator",
			Description: "Administers the platform.", System: true, CreatedAt: now, UpdatedAt: now,
		}); err != nil {
			t.Fatalf("create admin role: %v", err)
		}
	}
	instructorRole, err := repository.FindRoleByKey(ctx, identity.PrivilegedRoleInstructor)
	if err != nil {
		instructorRole, err = repository.CreateRole(ctx, identity.Role{
			ID: invitationInstructorRoleID, Key: identity.PrivilegedRoleInstructor, Name: "Academy instructor",
			Description: "Delivers Academy learning.", System: true, CreatedAt: now, UpdatedAt: now,
		})
		if err != nil {
			t.Fatalf("create instructor role: %v", err)
		}
	}
	ownerRole, err := repository.FindRoleByKey(ctx, "platform.owner")
	if err != nil {
		ownerRole, err = repository.CreateRole(ctx, identity.Role{
			ID: invitationOwnerRoleID, Key: "platform.owner", Name: "Platform owner",
			Description: "Invites privileged users.", System: true, CreatedAt: now, UpdatedAt: now,
		})
		if err != nil {
			t.Fatalf("create owner role: %v", err)
		}
	}
	inviteAdminPerm, err := repository.FindPermissionByKey(ctx, identity.PermissionInviteAdministrator)
	if err != nil {
		inviteAdminPerm, err = repository.CreatePermission(ctx, identity.Permission{
			ID: inviteAdminPermissionID, Key: identity.PermissionInviteAdministrator, Name: "Invite administrators", Description: "Invites platform administrators.", CreatedAt: now, UpdatedAt: now,
		})
		if err != nil {
			t.Fatalf("create invite admin permission: %v", err)
		}
	}
	inviteInstructorPerm, err := repository.FindPermissionByKey(ctx, identity.PermissionInviteInstructor)
	if err != nil {
		inviteInstructorPerm, err = repository.CreatePermission(ctx, identity.Permission{
			ID: inviteInstructorPermID, Key: identity.PermissionInviteInstructor, Name: "Invite instructors", Description: "Invites Academy instructors.", CreatedAt: now, UpdatedAt: now,
		})
		if err != nil {
			t.Fatalf("create invite instructor permission: %v", err)
		}
	}
	instructorCapability, err := repository.FindPermissionByKey(ctx, "academy.course.manage")
	if err != nil {
		instructorCapability, err = repository.CreatePermission(ctx, identity.Permission{
			ID: instructorCapabilityID, Key: "academy.course.manage", Name: "Manage courses", Description: "Manages Academy courses.", CreatedAt: now, UpdatedAt: now,
		})
		if err != nil {
			t.Fatalf("create course manage permission: %v", err)
		}
	}
	for _, permissionID := range []identity.PermissionID{
		inviteAdminPerm.ID, inviteInstructorPerm.ID,
	} {
		if _, err := repository.GrantPermission(ctx, identity.RolePermission{
			RoleID: ownerRole.ID, PermissionID: permissionID, GrantedAt: now,
		}); err != nil && !errors.Is(err, identity.ErrRolePermissionAlreadyGranted) {
			t.Fatalf("grant owner invitation permission: %v", err)
		}
	}
	if _, err := repository.GrantPermission(ctx, identity.RolePermission{
		RoleID:       instructorRole.ID,
		PermissionID: instructorCapability.ID,
		GrantedAt:    now,
	}); err != nil && !errors.Is(err, identity.ErrRolePermissionAlreadyGranted) {
		t.Fatalf("grant instructor capability: %v", err)
	}
	if _, err := repository.AssignRole(ctx, identity.RoleAssignment{
		ID: invitationOwnerAssignID, UserID: inviterID,
		RoleID: ownerRole.ID, GrantedAt: now,
	}); err != nil && !errors.Is(err, identity.ErrRoleAlreadyAssigned) {
		t.Fatalf("assign owner role: %v", err)
	}
}

func assertInvitationStoredSafely(
	t *testing.T,
	ctx context.Context,
	pool interface {
		QueryRow(context.Context, string, ...any) pgx.Row
	},
	created identity.CreatedInvitation,
) {
	t.Helper()
	var digestLength, assignments, credentials int
	var status, roleKey string
	if err := pool.QueryRow(ctx, `
		SELECT
		    OCTET_LENGTH(ots.secret_digest),
		    ots.status,
		    r.role_key,
		    (SELECT COUNT(*) FROM auth.role_assignments WHERE user_id = ots.user_id),
		    (SELECT COUNT(*) FROM auth.credentials WHERE user_id = ots.user_id)
		FROM auth.one_time_secrets AS ots
		JOIN auth.invitations AS i
		  ON i.one_time_secret_id = ots.id
		 AND i.one_time_secret_purpose = ots.purpose
		JOIN auth.roles AS r ON r.id = i.role_id
		WHERE ots.id = $1::uuid`,
		created.Secret.ID,
	).Scan(&digestLength, &status, &roleKey, &assignments, &credentials); err != nil {
		t.Fatalf("inspect stored invitation: %v", err)
	}
	if digestLength != 32 || status != "active" ||
		roleKey != identity.PrivilegedRoleInstructor || assignments != 0 || credentials != 0 {
		t.Errorf(
			"stored invitation digest/status/role/assignments/credentials = %d/%s/%s/%d/%d",
			digestLength, status, roleKey, assignments, credentials,
		)
	}
}

func acceptInvitationConcurrently(
	t *testing.T,
	ctx context.Context,
	service *identity.InvitationService,
	token string,
	password []byte,
) identity.User {
	t.Helper()
	const workers = 6
	start := make(chan struct{})
	results := make(chan identity.User, workers)
	errorsChannel := make(chan error, workers)
	var successes atomic.Int32
	var invalid atomic.Int32
	var waitGroup sync.WaitGroup
	for worker := 0; worker < workers; worker++ {
		waitGroup.Add(1)
		go func() {
			defer waitGroup.Done()
			<-start
			user, err := service.Accept(ctx, identity.AcceptInvitationInput{
				Token: token, Password: password,
			})
			switch {
			case err == nil:
				successes.Add(1)
				results <- user
			case errors.Is(err, identity.ErrInvalidInvitation):
				invalid.Add(1)
			default:
				errorsChannel <- err
			}
		}()
	}
	close(start)
	waitGroup.Wait()
	close(results)
	close(errorsChannel)
	for err := range errorsChannel {
		t.Errorf("concurrent invitation acceptance error = %v", err)
	}
	if successes.Load() != 1 || invalid.Load() != workers-1 {
		t.Fatalf(
			"concurrent invitation successes/invalid = %d/%d, want 1/%d",
			successes.Load(), invalid.Load(), workers-1,
		)
	}
	return <-results
}

func assertAcceptedInvitationState(
	t *testing.T,
	ctx context.Context,
	pool interface {
		QueryRow(context.Context, string, ...any) pgx.Row
	},
	created identity.CreatedInvitation,
	accepted identity.User,
) {
	t.Helper()
	var secretStatus, credentialStatus, roleKey string
	var mustChange bool
	if err := pool.QueryRow(ctx, `
		SELECT ots.status, c.status, c.must_change_at_next_login, r.role_key
		FROM auth.one_time_secrets AS ots
		JOIN auth.credentials AS c ON c.user_id = ots.user_id
		JOIN auth.role_assignments AS ra ON ra.user_id = ots.user_id
		JOIN auth.roles AS r ON r.id = ra.role_id
		WHERE ots.id = $1::uuid AND ots.user_id = $2::uuid`,
		created.Secret.ID, accepted.ID,
	).Scan(&secretStatus, &credentialStatus, &mustChange, &roleKey); err != nil {
		t.Fatalf("inspect accepted invitation: %v", err)
	}
	if secretStatus != "consumed" || credentialStatus != "active" ||
		!mustChange || roleKey != identity.PrivilegedRoleInstructor {
		t.Errorf(
			"accepted state = %s/%s/%t/%s",
			secretStatus, credentialStatus, mustChange, roleKey,
		)
	}
}
