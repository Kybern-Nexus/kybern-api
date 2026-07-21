package identity

import "time"

type Role struct {
	ID          RoleID
	Key         string
	Name        string
	Description string
	System      bool
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

func (role Role) Validate() error {
	if err := validateRoleID(role.ID); err != nil {
		return err
	}
	if err := validateKey("role_key", role.Key); err != nil {
		return err
	}
	if err := validateName("role_name", role.Name); err != nil {
		return err
	}
	if err := validateDescription("role_description", role.Description); err != nil {
		return err
	}
	return validateTimeline(role.CreatedAt, role.UpdatedAt)
}

type Permission struct {
	ID          PermissionID
	Key         string
	Name        string
	Description string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

func (permission Permission) Validate() error {
	if err := validatePermissionID(permission.ID); err != nil {
		return err
	}
	if err := validateKey("permission_key", permission.Key); err != nil {
		return err
	}
	if err := validateName("permission_name", permission.Name); err != nil {
		return err
	}
	if err := validateDescription(
		"permission_description",
		permission.Description,
	); err != nil {
		return err
	}
	return validateTimeline(permission.CreatedAt, permission.UpdatedAt)
}

type RolePermission struct {
	RoleID       RoleID
	PermissionID PermissionID
	GrantedAt    time.Time
}

func (grant RolePermission) Validate() error {
	if err := validateRoleID(grant.RoleID); err != nil {
		return err
	}
	if err := validatePermissionID(grant.PermissionID); err != nil {
		return err
	}
	return validateTime("granted_at", grant.GrantedAt)
}

type RoleAssignment struct {
	ID        RoleAssignmentID
	UserID    UserID
	RoleID    RoleID
	GrantedBy *UserID
	GrantedAt time.Time
	ExpiresAt *time.Time
	RevokedAt *time.Time
}

func (assignment RoleAssignment) Validate() error {
	if err := validateRoleAssignmentID(assignment.ID); err != nil {
		return err
	}
	if err := validateUserID(assignment.UserID); err != nil {
		return err
	}
	if err := validateRoleID(assignment.RoleID); err != nil {
		return err
	}
	if assignment.GrantedBy != nil {
		if err := validateUUID("granted_by", string(*assignment.GrantedBy)); err != nil {
			return err
		}
	}
	if err := validateTime("granted_at", assignment.GrantedAt); err != nil {
		return err
	}
	if assignment.ExpiresAt != nil &&
		!assignment.ExpiresAt.After(assignment.GrantedAt) {
		return invalidField("expires_at", "must follow granted_at")
	}
	if assignment.RevokedAt != nil &&
		assignment.RevokedAt.Before(assignment.GrantedAt) {
		return invalidField("revoked_at", "must not precede granted_at")
	}
	return nil
}

func (assignment RoleAssignment) ActiveAt(at time.Time) bool {
	if at.IsZero() || at.Before(assignment.GrantedAt) || assignment.RevokedAt != nil {
		return false
	}
	return assignment.ExpiresAt == nil || at.Before(*assignment.ExpiresAt)
}
