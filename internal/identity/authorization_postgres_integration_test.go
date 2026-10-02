package identity_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

const (
	authorizationGrantorID    identity.UserID           = "a1111111-1111-4111-8111-111111111111"
	authorizationSubjectID    identity.UserID           = "a2222222-2222-4222-8222-222222222222"
	authorizationRacerID      identity.UserID           = "a3333333-3333-4333-8333-333333333333"
	authorizationRoleID       identity.RoleID           = "b1111111-1111-4111-8111-111111111111"
	authorizationOtherRoleID  identity.RoleID           = "b2222222-2222-4222-8222-222222222222"
	authorizationPermissionID identity.PermissionID     = "c1111111-1111-4111-8111-111111111111"
	authorizationOtherPermID  identity.PermissionID     = "c2222222-2222-4222-8222-222222222222"
	authorizationAssignmentID identity.RoleAssignmentID = "d1111111-1111-4111-8111-111111111111"
)

func TestAuthorizationRepositoryAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(
		t, integration.WithMigrations(migrations.Files),
	)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	pool := testDatabase.OpenPool(t)
	users := identity.NewUserRepository(pool)
	repository := identity.NewAuthorizationRepository(pool)
	now := time.Now().UTC().Truncate(time.Microsecond)

	grantor := createActiveAuthorizationUser(
		t, ctx, users, authorizationGrantorID, "grantor@example.com", now,
	)
	subject := createActiveAuthorizationUser(
		t, ctx, users, authorizationSubjectID, "subject@example.com", now,
	)
	createActiveAuthorizationUser(
		t, ctx, users, authorizationRacerID, "racer@example.com", now,
	)

	role := createAuthorizationRole(t, ctx, repository, authorizationRoleID, now)
	permission := createAuthorizationPermission(
		t, ctx, repository, authorizationPermissionID, now,
	)
	assertAuthorizationCatalogueLifecycle(t, ctx, repository, role, permission)
	assertAuthorizationEvaluationLifecycle(
		t, ctx, repository, users, subject, grantor, role, permission, now,
	)
	assertConcurrentRoleAssignment(t, ctx, repository, grantor.ID, now)
	assertAuthorizationForeignKeys(t, ctx, repository, now)
}

func createActiveAuthorizationUser(
	t *testing.T,
	ctx context.Context,
	repository *identity.UserRepository,
	id identity.UserID,
	email string,
	createdAt time.Time,
) identity.User {
	t.Helper()
	user := createIntegrationUser(t, ctx, repository, id, email, createdAt)
	activatedAt := createdAt.Add(time.Second)
	user.Status = identity.UserStatusActive
	user.StatusChangedAt = activatedAt
	user.UpdatedAt = activatedAt
	active, err := repository.Update(ctx, user, createdAt)
	if err != nil {
		t.Fatalf("activate authorization user %q: %v", id, err)
	}
	return active
}

func createAuthorizationRole(
	t *testing.T,
	ctx context.Context,
	repository *identity.AuthorizationRepository,
	id identity.RoleID,
	createdAt time.Time,
) identity.Role {
	t.Helper()
	role := identity.Role{
		ID: id, Key: "test.authorization.role", Name: "Test authorization role",
		Description: "Manages Academy learning delivery.", System: true,
		CreatedAt: createdAt, UpdatedAt: createdAt,
	}
	stored, err := repository.CreateRole(ctx, role)
	if err != nil {
		t.Fatalf("create authorization role: %v", err)
	}
	return stored
}

func createAuthorizationPermission(
	t *testing.T,
	ctx context.Context,
	repository *identity.AuthorizationRepository,
	id identity.PermissionID,
	createdAt time.Time,
) identity.Permission {
	t.Helper()
	permission := identity.Permission{
		ID: id, Key: "academy.course.manage", Name: "Manage courses",
		Description: "Creates and changes Academy courses.",
		CreatedAt:   createdAt, UpdatedAt: createdAt,
	}
	stored, err := repository.CreatePermission(ctx, permission)
	if err != nil {
		t.Fatalf("create authorization permission: %v", err)
	}
	return stored
}

func assertAuthorizationCatalogueLifecycle(
	t *testing.T,
	ctx context.Context,
	repository *identity.AuthorizationRepository,
	role identity.Role,
	permission identity.Permission,
) {
	t.Helper()
	byRoleID, err := repository.FindRoleByID(ctx, role.ID)
	if err != nil {
		t.Fatalf("find role by ID: %v", err)
	}
	byPermissionKey, err := repository.FindPermissionByKey(ctx, permission.Key)
	if err != nil {
		t.Fatalf("find permission by key: %v", err)
	}
	if byRoleID.Key != role.Key || byPermissionKey.ID != permission.ID {
		t.Errorf("catalogue lookup = %+v / %+v", byRoleID, byPermissionKey)
	}

	rolePrevious := role.UpdatedAt
	role.Name = "Lead Academy instructor"
	role.UpdatedAt = role.UpdatedAt.Add(2 * time.Second)
	role, err = repository.UpdateRole(ctx, role, rolePrevious)
	if err != nil || role.Name != "Lead Academy instructor" {
		t.Fatalf("update role = %+v, %v", role, err)
	}
	staleRole := role
	staleRole.UpdatedAt = role.UpdatedAt.Add(time.Second)
	_, err = repository.UpdateRole(ctx, staleRole, rolePrevious)
	if !errors.Is(err, identity.ErrConcurrentRepositoryUpdate) {
		t.Errorf("stale role update error = %v", err)
	}
	changedRoleKey := role
	changedRoleKey.Key = "academy.instructor-renamed"
	changedRoleKey.UpdatedAt = role.UpdatedAt.Add(time.Second)
	_, err = repository.UpdateRole(ctx, changedRoleKey, role.UpdatedAt)
	if !errors.Is(err, identity.ErrConcurrentRepositoryUpdate) {
		t.Errorf("changed stable role key error = %v", err)
	}

	permissionPrevious := permission.UpdatedAt
	permission.Description = "Creates, updates, and archives Academy courses."
	permission.UpdatedAt = permission.UpdatedAt.Add(2 * time.Second)
	permission, err = repository.UpdatePermission(ctx, permission, permissionPrevious)
	if err != nil || permission.Description == "" {
		t.Fatalf("update permission = %+v, %v", permission, err)
	}
	changedPermissionKey := permission
	changedPermissionKey.Key = "academy.course.administer"
	changedPermissionKey.UpdatedAt = permission.UpdatedAt.Add(time.Second)
	_, err = repository.UpdatePermission(
		ctx, changedPermissionKey, permission.UpdatedAt,
	)
	if !errors.Is(err, identity.ErrConcurrentRepositoryUpdate) {
		t.Errorf("changed stable permission key error = %v", err)
	}

	duplicateRole := role
	duplicateRole.ID = authorizationOtherRoleID
	duplicateRole.CreatedAt = role.UpdatedAt
	duplicateRole.UpdatedAt = role.UpdatedAt
	_, err = repository.CreateRole(ctx, duplicateRole)
	if !errors.Is(err, identity.ErrRoleKeyAlreadyExists) {
		t.Errorf("duplicate role key error = %v", err)
	}
	duplicatePermission := permission
	duplicatePermission.ID = authorizationOtherPermID
	duplicatePermission.CreatedAt = permission.UpdatedAt
	duplicatePermission.UpdatedAt = permission.UpdatedAt
	_, err = repository.CreatePermission(ctx, duplicatePermission)
	if !errors.Is(err, identity.ErrPermissionKeyAlreadyExists) {
		t.Errorf("duplicate permission key error = %v", err)
	}
}

func assertAuthorizationEvaluationLifecycle(
	t *testing.T,
	ctx context.Context,
	repository *identity.AuthorizationRepository,
	users *identity.UserRepository,
	subject identity.User,
	grantor identity.User,
	role identity.Role,
	permission identity.Permission,
	now time.Time,
) {
	t.Helper()
	grantAt := now.Add(10 * time.Second)
	grant := identity.RolePermission{
		RoleID: role.ID, PermissionID: permission.ID, GrantedAt: grantAt,
	}
	if _, err := repository.GrantPermission(ctx, grant); err != nil {
		t.Fatalf("grant role permission: %v", err)
	}
	_, err := repository.GrantPermission(ctx, grant)
	if !errors.Is(err, identity.ErrRolePermissionAlreadyGranted) {
		t.Errorf("duplicate permission grant error = %v", err)
	}

	expiresAt := grantAt.Add(time.Hour)
	assignment := identity.RoleAssignment{
		ID: authorizationAssignmentID, UserID: subject.ID, RoleID: role.ID,
		GrantedBy: &grantor.ID, GrantedAt: now.Add(5 * time.Second), ExpiresAt: &expiresAt,
	}
	stored, err := repository.AssignRole(ctx, assignment)
	if err != nil {
		t.Fatalf("assign role: %v", err)
	}
	found, err := repository.FindRoleAssignmentByID(ctx, stored.ID)
	if err != nil || found.ID != stored.ID {
		t.Fatalf("find role assignment = %+v, %v", found, err)
	}

	assertPermissionDecision(t, ctx, repository, subject.ID, permission.Key, now, false)
	assertPermissionDecision(
		t, ctx, repository, subject.ID, permission.Key, grantAt.Add(time.Microsecond), true,
	)
	assertPermissionDecision(t, ctx, repository, subject.ID, permission.Key, expiresAt, false)

	revokedAt := grantAt.Add(time.Minute)
	revoked, err := repository.RevokeRoleAssignment(ctx, stored.ID, revokedAt)
	if err != nil || revoked.RevokedAt == nil || !revoked.RevokedAt.Equal(revokedAt) {
		t.Fatalf("revoke assignment = %+v, %v", revoked, err)
	}
	_, err = repository.RevokeRoleAssignment(ctx, stored.ID, revokedAt.Add(time.Second))
	if !errors.Is(err, identity.ErrRoleAssignmentNotActive) {
		t.Errorf("second assignment revocation error = %v", err)
	}
	assertPermissionDecision(
		t, ctx, repository, subject.ID, permission.Key, revokedAt.Add(time.Second), false,
	)

	replacement := assignment
	replacement.ID = "d2222222-2222-4222-8222-222222222222"
	replacement.GrantedAt = revokedAt.Add(time.Second)
	replacement.ExpiresAt = nil
	if _, err := repository.AssignRole(ctx, replacement); err != nil {
		t.Fatalf("reassign revoked role: %v", err)
	}
	assertPermissionDecision(
		t, ctx, repository, subject.ID, permission.Key, replacement.GrantedAt, true,
	)

	suspendedAt := replacement.GrantedAt.Add(time.Second)
	previousUpdatedAt := subject.UpdatedAt
	subject.Status = identity.UserStatusSuspended
	subject.StatusChangedAt = suspendedAt
	subject.UpdatedAt = suspendedAt
	if _, err := users.Update(ctx, subject, previousUpdatedAt); err != nil {
		t.Fatalf("suspend authorized user: %v", err)
	}
	assertPermissionDecision(
		t, ctx, repository, subject.ID, permission.Key, suspendedAt, false,
	)

	if _, err := repository.RevokePermission(ctx, role.ID, permission.ID); err != nil {
		t.Fatalf("revoke role permission: %v", err)
	}
	_, err = repository.RevokePermission(ctx, role.ID, permission.ID)
	if !errors.Is(err, identity.ErrRolePermissionNotFound) {
		t.Errorf("second permission revocation error = %v", err)
	}
	_, err = repository.HasPermissionAt(
		ctx, subject.ID, "academy.course.unknown", suspendedAt,
	)
	if !errors.Is(err, identity.ErrPermissionNotFound) {
		t.Errorf("unknown permission evaluation error = %v", err)
	}
	_, err = repository.HasPermissionAt(
		ctx, "eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee", permission.Key, suspendedAt,
	)
	if !errors.Is(err, identity.ErrUserNotFound) {
		t.Errorf("unknown user evaluation error = %v", err)
	}
}

func assertPermissionDecision(
	t *testing.T,
	ctx context.Context,
	repository *identity.AuthorizationRepository,
	userID identity.UserID,
	permissionKey string,
	at time.Time,
	want bool,
) {
	t.Helper()
	got, err := repository.HasPermissionAt(ctx, userID, permissionKey, at)
	if err != nil || got != want {
		t.Errorf("HasPermissionAt(%s) = %t, %v; want %t", at, got, err, want)
	}
}

func assertConcurrentRoleAssignment(
	t *testing.T,
	ctx context.Context,
	repository *identity.AuthorizationRepository,
	grantorID identity.UserID,
	now time.Time,
) {
	t.Helper()
	role := identity.Role{
		ID: authorizationOtherRoleID, Key: "academy.reviewer", Name: "Academy reviewer",
		Description: "Reviews Academy content.", CreatedAt: now, UpdatedAt: now,
	}
	if _, err := repository.CreateRole(ctx, role); err != nil {
		t.Fatalf("create concurrent assignment role: %v", err)
	}

	const workers = 8
	var successes atomic.Int32
	var expectedConflicts atomic.Int32
	errorsChannel := make(chan error, workers)
	start := make(chan struct{})
	var waitGroup sync.WaitGroup
	for worker := 0; worker < workers; worker++ {
		waitGroup.Add(1)
		go func(worker int) {
			defer waitGroup.Done()
			<-start
			assignment := identity.RoleAssignment{
				ID: identity.RoleAssignmentID(fmt.Sprintf(
					"f000000%d-0000-4000-8000-00000000000%d", worker, worker,
				)),
				UserID: authorizationRacerID, RoleID: role.ID,
				GrantedBy: &grantorID, GrantedAt: now.Add(time.Minute),
			}
			_, err := repository.AssignRole(ctx, assignment)
			switch {
			case err == nil:
				successes.Add(1)
			case errors.Is(err, identity.ErrRoleAlreadyAssigned):
				expectedConflicts.Add(1)
			default:
				errorsChannel <- err
			}
		}(worker)
	}
	close(start)
	waitGroup.Wait()
	close(errorsChannel)
	for err := range errorsChannel {
		t.Errorf("concurrent assignment error = %v", err)
	}
	if successes.Load() != 1 || expectedConflicts.Load() != workers-1 {
		t.Errorf(
			"concurrent assignments successes/conflicts = %d/%d, want 1/%d",
			successes.Load(), expectedConflicts.Load(), workers-1,
		)
	}
}

func assertAuthorizationForeignKeys(
	t *testing.T,
	ctx context.Context,
	repository *identity.AuthorizationRepository,
	now time.Time,
) {
	t.Helper()
	missingRole := identity.RolePermission{
		RoleID:       "eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee",
		PermissionID: authorizationPermissionID,
		GrantedAt:    now,
	}
	_, err := repository.GrantPermission(ctx, missingRole)
	if !errors.Is(err, identity.ErrRoleNotFound) {
		t.Errorf("missing grant role error = %v", err)
	}
	missingUser := identity.RoleAssignment{
		ID:        "eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee",
		UserID:    "ffffffff-ffff-4fff-8fff-ffffffffffff",
		RoleID:    authorizationRoleID,
		GrantedAt: now,
	}
	_, err = repository.AssignRole(ctx, missingUser)
	if !errors.Is(err, identity.ErrUserNotFound) {
		t.Errorf("missing assignment user error = %v", err)
	}
}
