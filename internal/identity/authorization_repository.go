package identity

import (
	"context"
	"errors"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/jackc/pgx/v5"
)

const roleProjection = `
    id::text,
    role_key,
    name,
    description,
    system,
    created_at,
    updated_at`

const permissionProjection = `
    id::text,
    permission_key,
    name,
    description,
    created_at,
    updated_at`

const rolePermissionProjection = `
    role_id::text,
    permission_id::text,
    granted_at`

const roleAssignmentProjection = `
    id::text,
    user_id::text,
    role_id::text,
    granted_by::text,
    granted_at,
    expires_at,
    revoked_at`

// AuthorizationRepository persists the platform authorization catalogue and
// role assignments. Resource-specific authorization remains in the business
// module that owns the resource.
type AuthorizationRepository struct {
	db database.DBTX
}

func NewAuthorizationRepository(db database.DBTX) *AuthorizationRepository {
	return &AuthorizationRepository{db: db}
}

func (repository *AuthorizationRepository) available() error {
	if repository == nil || repository.db == nil {
		return ErrRepositoryUnavailable
	}
	return nil
}

func (repository *AuthorizationRepository) CreateRole(
	ctx context.Context,
	role Role,
) (Role, error) {
	if err := repository.available(); err != nil {
		return Role{}, err
	}
	if err := role.Validate(); err != nil {
		return Role{}, err
	}
	stored, err := scanRole(repository.db.QueryRow(ctx, `
		INSERT INTO auth.roles (
		    id, role_key, name, description, system, created_at, updated_at
		) VALUES ($1::uuid, $2, $3, $4, $5, $6, $7)
		RETURNING `+roleProjection,
		role.ID, role.Key, role.Name, role.Description, role.System,
		role.CreatedAt, role.UpdatedAt,
	))
	if err != nil {
		return Role{}, mapAuthorizationWriteError("create identity role", err)
	}
	return stored, nil
}

func (repository *AuthorizationRepository) FindRoleByID(
	ctx context.Context,
	id RoleID,
) (Role, error) {
	if err := repository.available(); err != nil {
		return Role{}, err
	}
	if err := validateRoleID(id); err != nil {
		return Role{}, err
	}
	role, err := scanRole(repository.db.QueryRow(ctx, `
		SELECT `+roleProjection+`
		FROM auth.roles
		WHERE id = $1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Role{}, ErrRoleNotFound
	}
	if err != nil {
		return Role{}, mapSessionReadError("find identity role by ID", err)
	}
	return role, nil
}

func (repository *AuthorizationRepository) FindRoleByKey(
	ctx context.Context,
	key string,
) (Role, error) {
	if err := repository.available(); err != nil {
		return Role{}, err
	}
	if err := validateKey("role_key", key); err != nil {
		return Role{}, err
	}
	role, err := scanRole(repository.db.QueryRow(ctx, `
		SELECT `+roleProjection+`
		FROM auth.roles
		WHERE role_key = $1`, key))
	if errors.Is(err, pgx.ErrNoRows) {
		return Role{}, ErrRoleNotFound
	}
	if err != nil {
		return Role{}, mapSessionReadError("find identity role by key", err)
	}
	return role, nil
}

func (repository *AuthorizationRepository) UpdateRole(
	ctx context.Context,
	role Role,
	expectedUpdatedAt time.Time,
) (Role, error) {
	if err := repository.available(); err != nil {
		return Role{}, err
	}
	if err := role.Validate(); err != nil {
		return Role{}, err
	}
	if err := validateRepositoryUpdate(role.UpdatedAt, expectedUpdatedAt); err != nil {
		return Role{}, err
	}
	stored, err := scanRole(repository.db.QueryRow(ctx, `
		UPDATE auth.roles
		SET name = $3, description = $4, system = $5, updated_at = $6
		WHERE id = $1::uuid
		  AND role_key = $2
		  AND updated_at = $7
		  AND created_at = $8
		RETURNING `+roleProjection,
		role.ID, role.Key, role.Name, role.Description, role.System,
		role.UpdatedAt, expectedUpdatedAt, role.CreatedAt,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return Role{}, ErrConcurrentRepositoryUpdate
	}
	if err != nil {
		return Role{}, mapAuthorizationWriteError("update identity role", err)
	}
	return stored, nil
}

func (repository *AuthorizationRepository) CreatePermission(
	ctx context.Context,
	permission Permission,
) (Permission, error) {
	if err := repository.available(); err != nil {
		return Permission{}, err
	}
	if err := permission.Validate(); err != nil {
		return Permission{}, err
	}
	stored, err := scanPermission(repository.db.QueryRow(ctx, `
		INSERT INTO auth.permissions (
		    id, permission_key, name, description, created_at, updated_at
		) VALUES ($1::uuid, $2, $3, $4, $5, $6)
		RETURNING `+permissionProjection,
		permission.ID, permission.Key, permission.Name,
		permission.Description, permission.CreatedAt, permission.UpdatedAt,
	))
	if err != nil {
		return Permission{}, mapAuthorizationWriteError("create identity permission", err)
	}
	return stored, nil
}

func (repository *AuthorizationRepository) FindPermissionByID(
	ctx context.Context,
	id PermissionID,
) (Permission, error) {
	if err := repository.available(); err != nil {
		return Permission{}, err
	}
	if err := validatePermissionID(id); err != nil {
		return Permission{}, err
	}
	permission, err := scanPermission(repository.db.QueryRow(ctx, `
		SELECT `+permissionProjection+`
		FROM auth.permissions
		WHERE id = $1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Permission{}, ErrPermissionNotFound
	}
	if err != nil {
		return Permission{}, mapSessionReadError("find identity permission by ID", err)
	}
	return permission, nil
}

func (repository *AuthorizationRepository) FindPermissionByKey(
	ctx context.Context,
	key string,
) (Permission, error) {
	if err := repository.available(); err != nil {
		return Permission{}, err
	}
	if err := validateKey("permission_key", key); err != nil {
		return Permission{}, err
	}
	permission, err := scanPermission(repository.db.QueryRow(ctx, `
		SELECT `+permissionProjection+`
		FROM auth.permissions
		WHERE permission_key = $1`, key))
	if errors.Is(err, pgx.ErrNoRows) {
		return Permission{}, ErrPermissionNotFound
	}
	if err != nil {
		return Permission{}, mapSessionReadError("find identity permission by key", err)
	}
	return permission, nil
}

func (repository *AuthorizationRepository) UpdatePermission(
	ctx context.Context,
	permission Permission,
	expectedUpdatedAt time.Time,
) (Permission, error) {
	if err := repository.available(); err != nil {
		return Permission{}, err
	}
	if err := permission.Validate(); err != nil {
		return Permission{}, err
	}
	if err := validateRepositoryUpdate(permission.UpdatedAt, expectedUpdatedAt); err != nil {
		return Permission{}, err
	}
	stored, err := scanPermission(repository.db.QueryRow(ctx, `
		UPDATE auth.permissions
		SET name = $3, description = $4, updated_at = $5
		WHERE id = $1::uuid
		  AND permission_key = $2
		  AND updated_at = $6
		  AND created_at = $7
		RETURNING `+permissionProjection,
		permission.ID, permission.Key, permission.Name,
		permission.Description, permission.UpdatedAt,
		expectedUpdatedAt, permission.CreatedAt,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return Permission{}, ErrConcurrentRepositoryUpdate
	}
	if err != nil {
		return Permission{}, mapAuthorizationWriteError("update identity permission", err)
	}
	return stored, nil
}

func (repository *AuthorizationRepository) GrantPermission(
	ctx context.Context,
	grant RolePermission,
) (RolePermission, error) {
	if err := repository.available(); err != nil {
		return RolePermission{}, err
	}
	if err := grant.Validate(); err != nil {
		return RolePermission{}, err
	}
	stored, err := scanRolePermission(repository.db.QueryRow(ctx, `
		INSERT INTO auth.role_permissions (role_id, permission_id, granted_at)
		VALUES ($1::uuid, $2::uuid, $3)
		RETURNING `+rolePermissionProjection,
		grant.RoleID, grant.PermissionID, grant.GrantedAt,
	))
	if err != nil {
		return RolePermission{}, mapAuthorizationWriteError(
			"grant identity role permission", err,
		)
	}
	return stored, nil
}

func (repository *AuthorizationRepository) RevokePermission(
	ctx context.Context,
	roleID RoleID,
	permissionID PermissionID,
) (RolePermission, error) {
	if err := repository.available(); err != nil {
		return RolePermission{}, err
	}
	if err := validateRoleID(roleID); err != nil {
		return RolePermission{}, err
	}
	if err := validatePermissionID(permissionID); err != nil {
		return RolePermission{}, err
	}
	grant, err := scanRolePermission(repository.db.QueryRow(ctx, `
		DELETE FROM auth.role_permissions
		WHERE role_id = $1::uuid AND permission_id = $2::uuid
		RETURNING `+rolePermissionProjection,
		roleID, permissionID,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return RolePermission{}, ErrRolePermissionNotFound
	}
	if err != nil {
		return RolePermission{}, mapAuthorizationWriteError(
			"revoke identity role permission", err,
		)
	}
	return grant, nil
}

func (repository *AuthorizationRepository) AssignRole(
	ctx context.Context,
	assignment RoleAssignment,
) (RoleAssignment, error) {
	if err := repository.available(); err != nil {
		return RoleAssignment{}, err
	}
	if err := assignment.Validate(); err != nil {
		return RoleAssignment{}, err
	}
	stored, err := scanRoleAssignment(repository.db.QueryRow(ctx, `
		INSERT INTO auth.role_assignments (
		    id, user_id, role_id, granted_by, granted_at, expires_at, revoked_at
		) VALUES ($1::uuid, $2::uuid, $3::uuid, $4::uuid, $5, $6, $7)
		RETURNING `+roleAssignmentProjection,
		assignment.ID, assignment.UserID, assignment.RoleID,
		assignment.GrantedBy, assignment.GrantedAt,
		assignment.ExpiresAt, assignment.RevokedAt,
	))
	if err != nil {
		return RoleAssignment{}, mapAuthorizationWriteError(
			"assign identity role", err,
		)
	}
	return stored, nil
}

func (repository *AuthorizationRepository) FindRoleAssignmentByID(
	ctx context.Context,
	id RoleAssignmentID,
) (RoleAssignment, error) {
	if err := repository.available(); err != nil {
		return RoleAssignment{}, err
	}
	if err := validateRoleAssignmentID(id); err != nil {
		return RoleAssignment{}, err
	}
	assignment, err := scanRoleAssignment(repository.db.QueryRow(ctx, `
		SELECT `+roleAssignmentProjection+`
		FROM auth.role_assignments
		WHERE id = $1::uuid`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return RoleAssignment{}, ErrRoleAssignmentNotFound
	}
	if err != nil {
		return RoleAssignment{}, mapSessionReadError(
			"find identity role assignment by ID", err,
		)
	}
	return assignment, nil
}

func (repository *AuthorizationRepository) RevokeRoleAssignment(
	ctx context.Context,
	id RoleAssignmentID,
	revokedAt time.Time,
) (RoleAssignment, error) {
	if err := repository.available(); err != nil {
		return RoleAssignment{}, err
	}
	if err := validateRoleAssignmentID(id); err != nil {
		return RoleAssignment{}, err
	}
	if err := validateTime("revoked_at", revokedAt); err != nil {
		return RoleAssignment{}, err
	}
	assignment, err := scanRoleAssignment(repository.db.QueryRow(ctx, `
		UPDATE auth.role_assignments
		SET revoked_at = $2
		WHERE id = $1::uuid AND revoked_at IS NULL AND granted_at <= $2
		RETURNING `+roleAssignmentProjection,
		id, revokedAt,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return RoleAssignment{}, ErrRoleAssignmentNotActive
	}
	if err != nil {
		return RoleAssignment{}, mapAuthorizationWriteError(
			"revoke identity role assignment", err,
		)
	}
	return assignment, nil
}

// HasPermissionAt evaluates only platform-level grants. The query also checks
// user status so a suspended or disabled user fails closed even if an active
// role assignment remains stored.
func (repository *AuthorizationRepository) HasPermissionAt(
	ctx context.Context,
	userID UserID,
	permissionKey string,
	at time.Time,
) (bool, error) {
	if err := repository.available(); err != nil {
		return false, err
	}
	if err := validateUserID(userID); err != nil {
		return false, err
	}
	if err := validateKey("permission_key", permissionKey); err != nil {
		return false, err
	}
	if err := validateTime("evaluated_at", at); err != nil {
		return false, err
	}

	var userExists, permissionExists, allowed bool
	err := repository.db.QueryRow(ctx, `
		SELECT
		    EXISTS (SELECT 1 FROM auth.users WHERE id = $1::uuid),
		    EXISTS (SELECT 1 FROM auth.permissions WHERE permission_key = $2),
		    EXISTS (
		        SELECT 1
		        FROM auth.users AS u
		        JOIN auth.role_assignments AS ra ON ra.user_id = u.id
		        JOIN auth.role_permissions AS rp ON rp.role_id = ra.role_id
		        JOIN auth.permissions AS p ON p.id = rp.permission_id
		        WHERE u.id = $1::uuid
		          AND u.status = 'active'
		          AND p.permission_key = $2
		          AND ra.granted_at <= $3
		          AND rp.granted_at <= $3
		          AND (ra.expires_at IS NULL OR ra.expires_at > $3)
		          AND ra.revoked_at IS NULL
		          AND NOT EXISTS (
		              SELECT 1
		              FROM auth.credentials AS c
		              WHERE c.user_id = u.id
		                AND c.kind = 'password'
		                AND c.status = 'active'
		                AND c.must_change_at_next_login
		          )
		    )`,
		userID, permissionKey, at,
	).Scan(&userExists, &permissionExists, &allowed)
	if err != nil {
		return false, mapSessionReadError("evaluate identity permission", err)
	}
	if !userExists {
		return false, ErrUserNotFound
	}
	if !permissionExists {
		return false, ErrPermissionNotFound
	}
	return allowed, nil
}
