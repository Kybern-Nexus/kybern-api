package identity

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestAuthorizationRepositoryCreatesCatalogueAndAssignments(t *testing.T) {
	ctx := context.Background()
	now := testTime()
	role := testRole(now)
	permission := testPermission(now)
	grant := RolePermission{RoleID: role.ID, PermissionID: permission.ID, GrantedAt: now}
	assignment := testRoleAssignment(now)
	database := &repositoryDatabase{}
	repository := NewAuthorizationRepository(database)

	database.row = storedRoleRow(role)
	storedRole, err := repository.CreateRole(ctx, role)
	if err != nil || storedRole != role || !strings.Contains(database.query, "INSERT INTO auth.roles") {
		t.Fatalf("CreateRole() = %+v, %v; query = %q", storedRole, err, database.query)
	}

	database.row = storedPermissionRow(permission)
	storedPermission, err := repository.CreatePermission(ctx, permission)
	if err != nil || storedPermission != permission ||
		!strings.Contains(database.query, "INSERT INTO auth.permissions") {
		t.Fatalf("CreatePermission() = %+v, %v; query = %q", storedPermission, err, database.query)
	}

	database.row = storedRolePermissionRow(grant)
	storedGrant, err := repository.GrantPermission(ctx, grant)
	if err != nil || storedGrant != grant ||
		!strings.Contains(database.query, "INSERT INTO auth.role_permissions") {
		t.Fatalf("GrantPermission() = %+v, %v; query = %q", storedGrant, err, database.query)
	}

	database.row = storedRoleAssignmentRow(assignment)
	storedAssignment, err := repository.AssignRole(ctx, assignment)
	if err != nil || storedAssignment.ID != assignment.ID ||
		!strings.Contains(database.query, "INSERT INTO auth.role_assignments") {
		t.Fatalf("AssignRole() = %+v, %v; query = %q", storedAssignment, err, database.query)
	}
}

func TestAuthorizationRepositoryLookupsAndUpdates(t *testing.T) {
	ctx := context.Background()
	now := testTime()
	role := testRole(now)
	permission := testPermission(now)
	database := &repositoryDatabase{}
	repository := NewAuthorizationRepository(database)

	database.row = storedRoleRow(role)
	foundRole, err := repository.FindRoleByKey(ctx, role.Key)
	if err != nil || foundRole != role || database.arguments[0] != role.Key {
		t.Fatalf("FindRoleByKey() = %+v, %v", foundRole, err)
	}

	database.row = storedPermissionRow(permission)
	foundPermission, err := repository.FindPermissionByID(ctx, permission.ID)
	if err != nil || foundPermission != permission || database.arguments[0] != permission.ID {
		t.Fatalf("FindPermissionByID() = %+v, %v", foundPermission, err)
	}

	previousRoleTime := role.UpdatedAt
	role.Name = "Lead instructor"
	role.UpdatedAt = role.UpdatedAt.Add(time.Minute)
	database.row = storedRoleRow(role)
	updatedRole, err := repository.UpdateRole(ctx, role, previousRoleTime)
	if err != nil || updatedRole != role {
		t.Fatalf("UpdateRole() = %+v, %v", updatedRole, err)
	}
	if strings.Contains(database.query, "SET role_key") {
		t.Errorf("UpdateRole() query mutates stable role key: %q", database.query)
	}

	previousPermissionTime := permission.UpdatedAt
	permission.Description = "Creates, updates, and archives courses."
	permission.UpdatedAt = permission.UpdatedAt.Add(time.Minute)
	database.row = storedPermissionRow(permission)
	updatedPermission, err := repository.UpdatePermission(
		ctx, permission, previousPermissionTime,
	)
	if err != nil || updatedPermission != permission {
		t.Fatalf("UpdatePermission() = %+v, %v", updatedPermission, err)
	}
	if strings.Contains(database.query, "SET permission_key") {
		t.Errorf("UpdatePermission() query mutates stable permission key: %q", database.query)
	}
}

func TestAuthorizationRepositoryEvaluatesAndRevokes(t *testing.T) {
	ctx := context.Background()
	now := testTime()
	database := &repositoryDatabase{row: repositoryRow{scan: func(destinations ...any) error {
		*destinations[0].(*bool) = true
		*destinations[1].(*bool) = true
		*destinations[2].(*bool) = true
		return nil
	}}}
	repository := NewAuthorizationRepository(database)

	allowed, err := repository.HasPermissionAt(
		ctx, testUserID, "academy.course.manage", now,
	)
	if err != nil || !allowed {
		t.Fatalf("HasPermissionAt() = %t, %v", allowed, err)
	}
	if !strings.Contains(database.query, "u.status = 'active'") ||
		!strings.Contains(database.query, "rp.granted_at <= $3") ||
		!strings.Contains(database.query, "ra.expires_at > $3") ||
		!strings.Contains(database.query, "c.must_change_at_next_login") {
		t.Errorf("HasPermissionAt() query lacks lifecycle checks: %q", database.query)
	}

	assignment := testRoleAssignment(now)
	revokedAt := now.Add(time.Minute)
	assignment.RevokedAt = &revokedAt
	database.row = storedRoleAssignmentRow(assignment)
	revoked, err := repository.RevokeRoleAssignment(ctx, assignment.ID, revokedAt)
	if err != nil || revoked.RevokedAt == nil || !revoked.RevokedAt.Equal(revokedAt) {
		t.Fatalf("RevokeRoleAssignment() = %+v, %v", revoked, err)
	}
}

func TestAuthorizationRepositoryMapsConflictsAndMissingRecords(t *testing.T) {
	ctx := context.Background()
	now := testTime()
	repositoryWithError := func(err error) *AuthorizationRepository {
		return NewAuthorizationRepository(&repositoryDatabase{row: repositoryRow{
			scan: func(...any) error { return err },
		}})
	}

	_, err := repositoryWithError(pgx.ErrNoRows).FindRoleByID(ctx, testRoleID)
	if !errors.Is(err, ErrRoleNotFound) {
		t.Errorf("missing role error = %v", err)
	}
	_, err = repositoryWithError(pgx.ErrNoRows).FindPermissionByID(ctx, testPermissionID)
	if !errors.Is(err, ErrPermissionNotFound) {
		t.Errorf("missing permission error = %v", err)
	}
	_, err = repositoryWithError(pgx.ErrNoRows).RevokePermission(
		ctx, testRoleID, testPermissionID,
	)
	if !errors.Is(err, ErrRolePermissionNotFound) {
		t.Errorf("missing role permission error = %v", err)
	}
	_, err = repositoryWithError(pgx.ErrNoRows).RevokeRoleAssignment(
		ctx, testRoleAssignmentID, now,
	)
	if !errors.Is(err, ErrRoleAssignmentNotActive) {
		t.Errorf("inactive assignment error = %v", err)
	}

	duplicateRole := &pgconn.PgError{Code: "23505", ConstraintName: "roles_role_key_key"}
	_, err = repositoryWithError(duplicateRole).CreateRole(ctx, testRole(now))
	if !errors.Is(err, ErrRoleKeyAlreadyExists) {
		t.Errorf("duplicate role key error = %v", err)
	}
	duplicateAssignment := &pgconn.PgError{
		Code: "23505", ConstraintName: "uq_role_assignments_unrevoked_user_role",
	}
	_, err = repositoryWithError(duplicateAssignment).AssignRole(
		ctx, testRoleAssignment(now),
	)
	if !errors.Is(err, ErrRoleAlreadyAssigned) {
		t.Errorf("duplicate role assignment error = %v", err)
	}
}

func TestAuthorizationRepositoryRejectsInvalidInputWithoutQuery(t *testing.T) {
	database := &repositoryDatabase{}
	repository := NewAuthorizationRepository(database)
	_, err := repository.HasPermissionAt(
		context.Background(), testUserID, "not-namespaced", testTime(),
	)
	if !errors.Is(err, ErrInvalidModel) || database.queryCalls != 0 {
		t.Errorf("invalid permission key error/calls = %v/%d", err, database.queryCalls)
	}

	_, err = NewAuthorizationRepository(nil).FindRoleByID(
		context.Background(), testRoleID,
	)
	if !errors.Is(err, ErrRepositoryUnavailable) {
		t.Errorf("nil database error = %v", err)
	}
}

func TestAuthorizationRepositorySanitizesPostgreSQLReadErrors(t *testing.T) {
	secret := "sensitive-authorization-database-detail"
	database := &repositoryDatabase{row: repositoryRow{scan: func(...any) error {
		return &pgconn.PgError{
			Code: "XX000", Message: secret, Detail: "catalogue contains " + secret,
		}
	}}}
	_, err := NewAuthorizationRepository(database).FindRoleByID(
		context.Background(), testRoleID,
	)
	if !errors.Is(err, ErrRepositoryFailure) {
		t.Fatalf("FindRoleByID() error = %v, want ErrRepositoryFailure", err)
	}
	if strings.Contains(err.Error(), secret) {
		t.Errorf("FindRoleByID() leaked PostgreSQL detail: %q", err)
	}
}

func testRole(now time.Time) Role {
	return Role{
		ID: testRoleID, Key: "academy.instructor", Name: "Academy instructor",
		Description: "Manages learning delivery.", System: true,
		CreatedAt: now, UpdatedAt: now,
	}
}

func testPermission(now time.Time) Permission {
	return Permission{
		ID: testPermissionID, Key: "academy.course.manage", Name: "Manage courses",
		Description: "Creates and changes courses.", CreatedAt: now, UpdatedAt: now,
	}
}

func testRoleAssignment(now time.Time) RoleAssignment {
	grantor := testUserID
	expiresAt := now.Add(time.Hour)
	return RoleAssignment{
		ID: testRoleAssignmentID, UserID: testUserID, RoleID: testRoleID,
		GrantedBy: &grantor, GrantedAt: now, ExpiresAt: &expiresAt,
	}
}

func storedRoleRow(role Role) pgx.Row {
	return repositoryRow{scan: func(destinations ...any) error {
		*destinations[0].(*string) = string(role.ID)
		*destinations[1].(*string) = role.Key
		*destinations[2].(*string) = role.Name
		*destinations[3].(*string) = role.Description
		*destinations[4].(*bool) = role.System
		*destinations[5].(*time.Time) = role.CreatedAt
		*destinations[6].(*time.Time) = role.UpdatedAt
		return nil
	}}
}

func storedPermissionRow(permission Permission) pgx.Row {
	return repositoryRow{scan: func(destinations ...any) error {
		*destinations[0].(*string) = string(permission.ID)
		*destinations[1].(*string) = permission.Key
		*destinations[2].(*string) = permission.Name
		*destinations[3].(*string) = permission.Description
		*destinations[4].(*time.Time) = permission.CreatedAt
		*destinations[5].(*time.Time) = permission.UpdatedAt
		return nil
	}}
}

func storedRolePermissionRow(grant RolePermission) pgx.Row {
	return repositoryRow{scan: func(destinations ...any) error {
		*destinations[0].(*string) = string(grant.RoleID)
		*destinations[1].(*string) = string(grant.PermissionID)
		*destinations[2].(*time.Time) = grant.GrantedAt
		return nil
	}}
}

func storedRoleAssignmentRow(assignment RoleAssignment) pgx.Row {
	return repositoryRow{scan: func(destinations ...any) error {
		*destinations[0].(*string) = string(assignment.ID)
		*destinations[1].(*string) = string(assignment.UserID)
		*destinations[2].(*string) = string(assignment.RoleID)
		if assignment.GrantedBy != nil {
			value := string(*assignment.GrantedBy)
			*destinations[3].(**string) = &value
		}
		*destinations[4].(*time.Time) = assignment.GrantedAt
		*destinations[5].(**time.Time) = assignment.ExpiresAt
		*destinations[6].(**time.Time) = assignment.RevokedAt
		return nil
	}}
}
