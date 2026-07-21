package identity

import (
	"testing"
	"time"
)

const (
	testRoleID           RoleID           = "33333333-3333-4333-8333-333333333333"
	testPermissionID     PermissionID     = "44444444-4444-4444-8444-444444444444"
	testRoleAssignmentID RoleAssignmentID = "55555555-5555-4555-8555-555555555555"
)

func TestRoleAndPermissionValidateNamespacedKeys(t *testing.T) {
	now := testTime()
	role := Role{
		ID:          testRoleID,
		Key:         "academy.instructor",
		Name:        "Academy instructor",
		Description: "Manages learning delivery.",
		System:      true,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := role.Validate(); err != nil {
		t.Fatalf("Role.Validate() error = %v", err)
	}
	permission := Permission{
		ID:          testPermissionID,
		Key:         "academy.course.manage",
		Name:        "Manage Academy courses",
		Description: "Creates and changes course definitions.",
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := permission.Validate(); err != nil {
		t.Fatalf("Permission.Validate() error = %v", err)
	}
	grant := RolePermission{
		RoleID:       role.ID,
		PermissionID: permission.ID,
		GrantedAt:    now,
	}
	if err := grant.Validate(); err != nil {
		t.Fatalf("RolePermission.Validate() error = %v", err)
	}

	role.Key = "Academy..Admin"
	assertInvalidModelField(t, role.Validate(), "role_key")
	permission.Key = "academy.course."
	assertInvalidModelField(t, permission.Validate(), "permission_key")
	role.Key = "admin"
	assertInvalidModelField(t, role.Validate(), "role_key")
}

func TestRoleAssignmentLifecycle(t *testing.T) {
	grantedAt := testTime()
	expiresAt := grantedAt.Add(time.Hour)
	grantor := UserID("66666666-6666-4666-8666-666666666666")
	assignment := RoleAssignment{
		ID:        testRoleAssignmentID,
		UserID:    testUserID,
		RoleID:    testRoleID,
		GrantedBy: &grantor,
		GrantedAt: grantedAt,
		ExpiresAt: &expiresAt,
	}
	if err := assignment.Validate(); err != nil {
		t.Fatalf("RoleAssignment.Validate() error = %v", err)
	}
	if assignment.ActiveAt(grantedAt.Add(-time.Second)) {
		t.Error("RoleAssignment.ActiveAt() = true before grant")
	}
	if !assignment.ActiveAt(grantedAt) {
		t.Error("RoleAssignment.ActiveAt() = false at grant")
	}
	if assignment.ActiveAt(expiresAt) {
		t.Error("RoleAssignment.ActiveAt() = true at expiry")
	}

	revokedAt := grantedAt.Add(time.Minute)
	assignment.RevokedAt = &revokedAt
	if err := assignment.Validate(); err != nil {
		t.Fatalf("revoked RoleAssignment.Validate() error = %v", err)
	}
	if assignment.ActiveAt(grantedAt.Add(2 * time.Minute)) {
		t.Error("revoked RoleAssignment.ActiveAt() = true")
	}

	invalidExpiry := grantedAt
	assignment.ExpiresAt = &invalidExpiry
	assertInvalidModelField(t, assignment.Validate(), "expires_at")

	invalidGrantor := UserID("invalid")
	assignment.ExpiresAt = &expiresAt
	assignment.GrantedBy = &invalidGrantor
	assertInvalidModelField(t, assignment.Validate(), "granted_by")
}
