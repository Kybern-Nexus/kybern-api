package identity

import (
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	ErrRepositoryUnavailable            = errors.New("identity repository requires a database")
	ErrRepositoryFailure                = errors.New("identity repository operation failed")
	ErrUserNotFound                     = errors.New("identity user not found")
	ErrCredentialNotFound               = errors.New("identity credential not found")
	ErrUserAlreadyExists                = errors.New("identity user already exists")
	ErrCredentialAlreadyExists          = errors.New("identity credential already exists")
	ErrEmailAlreadyExists               = errors.New("identity email already exists")
	ErrActivePasswordCredentialExists   = errors.New("active password credential already exists")
	ErrConcurrentRepositoryUpdate       = errors.New("identity record changed or no longer exists")
	ErrSessionNotFound                  = errors.New("identity session not found")
	ErrSessionFamilyNotFound            = errors.New("identity session family not found")
	ErrSessionNotUsable                 = errors.New("identity session is not usable")
	ErrSessionReplayDetected            = errors.New("identity session refresh replay detected")
	ErrSessionSubjectNotActive          = errors.New("identity session subject is not active")
	ErrSessionAlreadyExists             = errors.New("identity session already exists")
	ErrSessionFamilyAlreadyExists       = errors.New("identity session family already exists")
	ErrSessionSecretAlreadyExists       = errors.New("identity session secret already exists")
	ErrRoleNotFound                     = errors.New("identity role not found")
	ErrPermissionNotFound               = errors.New("identity permission not found")
	ErrRolePermissionNotFound           = errors.New("identity role permission grant not found")
	ErrRoleAssignmentNotFound           = errors.New("identity role assignment not found")
	ErrRoleAlreadyExists                = errors.New("identity role already exists")
	ErrPermissionAlreadyExists          = errors.New("identity permission already exists")
	ErrRoleAssignmentAlreadyExists      = errors.New("identity role assignment already exists")
	ErrRoleKeyAlreadyExists             = errors.New("identity role key already exists")
	ErrPermissionKeyAlreadyExists       = errors.New("identity permission key already exists")
	ErrRolePermissionAlreadyGranted     = errors.New("identity role permission is already granted")
	ErrRoleAlreadyAssigned              = errors.New("identity role is already assigned")
	ErrRoleAssignmentNotActive          = errors.New("identity role assignment is not active")
	ErrOneTimeSecretNotFound            = errors.New("identity one-time secret not found")
	ErrOneTimeSecretNotUsable           = errors.New("identity one-time secret is not usable")
	ErrOneTimeSecretAlreadyExists       = errors.New("identity one-time secret already exists")
	ErrOneTimeSecretDigestAlreadyExists = errors.New(
		"identity one-time secret digest already exists",
	)
)

func validateRepositoryUpdate(
	updatedAt time.Time,
	expectedUpdatedAt time.Time,
) error {
	if expectedUpdatedAt.IsZero() {
		return invalidField("expected_updated_at", "is required")
	}
	if !updatedAt.After(expectedUpdatedAt) {
		return invalidField("updated_at", "must follow expected_updated_at")
	}
	return nil
}

func mapUserWriteError(operation string, err error) error {
	if err == nil {
		return nil
	}

	var pgError *pgconn.PgError
	if errors.As(err, &pgError) && pgError.Code == "23505" {
		switch pgError.ConstraintName {
		case "users_pkey":
			return fmt.Errorf("%s: %w", operation, ErrUserAlreadyExists)
		case "users_normalized_email_key":
			return fmt.Errorf("%s: %w", operation, ErrEmailAlreadyExists)
		}
	}
	if errors.As(err, &pgError) {
		return sanitizedPostgreSQLError(operation, pgError)
	}
	return fmt.Errorf("%s: %w", operation, err)
}

func mapCredentialWriteError(operation string, err error) error {
	if err == nil {
		return nil
	}

	var pgError *pgconn.PgError
	if errors.As(err, &pgError) {
		switch {
		case pgError.Code == "23505" && pgError.ConstraintName == "credentials_pkey":
			return fmt.Errorf("%s: %w", operation, ErrCredentialAlreadyExists)
		case pgError.Code == "23505" &&
			pgError.ConstraintName == "uq_credentials_active_password_per_user":
			return fmt.Errorf(
				"%s: %w",
				operation,
				ErrActivePasswordCredentialExists,
			)
		case pgError.Code == "23503" &&
			pgError.ConstraintName == "credentials_user_fk":
			return fmt.Errorf("%s: %w", operation, ErrUserNotFound)
		}
		return sanitizedPostgreSQLError(operation, pgError)
	}
	return fmt.Errorf("%s: %w", operation, err)
}

func mapAuthorizationWriteError(operation string, err error) error {
	if err == nil {
		return nil
	}

	var pgError *pgconn.PgError
	if !errors.As(err, &pgError) {
		return fmt.Errorf("%s: %w", operation, err)
	}

	if pgError.Code == "23505" {
		switch pgError.ConstraintName {
		case "roles_pkey":
			return fmt.Errorf("%s: %w", operation, ErrRoleAlreadyExists)
		case "roles_role_key_key":
			return fmt.Errorf("%s: %w", operation, ErrRoleKeyAlreadyExists)
		case "permissions_pkey":
			return fmt.Errorf("%s: %w", operation, ErrPermissionAlreadyExists)
		case "permissions_permission_key_key":
			return fmt.Errorf("%s: %w", operation, ErrPermissionKeyAlreadyExists)
		case "role_permissions_pkey":
			return fmt.Errorf("%s: %w", operation, ErrRolePermissionAlreadyGranted)
		case "role_assignments_pkey":
			return fmt.Errorf("%s: %w", operation, ErrRoleAssignmentAlreadyExists)
		case "uq_role_assignments_unrevoked_user_role":
			return fmt.Errorf("%s: %w", operation, ErrRoleAlreadyAssigned)
		}
	}
	if pgError.Code == "23503" {
		switch pgError.ConstraintName {
		case "role_permissions_role_fk", "role_assignments_role_fk":
			return fmt.Errorf("%s: %w", operation, ErrRoleNotFound)
		case "role_permissions_permission_fk":
			return fmt.Errorf("%s: %w", operation, ErrPermissionNotFound)
		case "role_assignments_user_fk", "role_assignments_granted_by_fk":
			return fmt.Errorf("%s: %w", operation, ErrUserNotFound)
		}
	}
	return sanitizedPostgreSQLError(operation, pgError)
}

func mapOneTimeSecretWriteError(operation string, err error) error {
	if err == nil {
		return nil
	}
	var pgError *pgconn.PgError
	if !errors.As(err, &pgError) {
		return fmt.Errorf("%s: %w", operation, err)
	}
	if pgError.Code == "23505" {
		switch pgError.ConstraintName {
		case "one_time_secrets_pkey":
			return fmt.Errorf("%s: %w", operation, ErrOneTimeSecretAlreadyExists)
		case "uq_one_time_secrets_active_user_purpose":
			return fmt.Errorf("%s: %w", operation, ErrOneTimeSecretAlreadyExists)
		case "one_time_secrets_secret_digest_key":
			return fmt.Errorf(
				"%s: %w",
				operation,
				ErrOneTimeSecretDigestAlreadyExists,
			)
		}
	}
	if pgError.Code == "23503" &&
		pgError.ConstraintName == "one_time_secrets_user_fk" {
		return fmt.Errorf("%s: %w", operation, ErrUserNotFound)
	}
	return sanitizedPostgreSQLError(operation, pgError)
}

func mapSessionReadError(operation string, err error) error {
	if err == nil {
		return nil
	}
	var pgError *pgconn.PgError
	if errors.As(err, &pgError) {
		return sanitizedPostgreSQLError(operation, pgError)
	}
	return fmt.Errorf("%s: %w", operation, err)
}

func mapSessionWriteError(operation string, err error) error {
	if err == nil {
		return nil
	}
	var pgError *pgconn.PgError
	if errors.As(err, &pgError) {
		if pgError.Code == "23505" {
			switch pgError.ConstraintName {
			case "session_families_pkey":
				return fmt.Errorf("%s: %w", operation, ErrSessionFamilyAlreadyExists)
			case "sessions_pkey":
				return fmt.Errorf("%s: %w", operation, ErrSessionAlreadyExists)
			case "sessions_secret_digest_key", "sessions_csrf_secret_digest_key":
				return fmt.Errorf("%s: %w", operation, ErrSessionSecretAlreadyExists)
			}
		}
		return sanitizedPostgreSQLError(operation, pgError)
	}
	return fmt.Errorf("%s: %w", operation, err)
}

func sanitizedPostgreSQLError(
	operation string,
	err *pgconn.PgError,
) error {
	return fmt.Errorf(
		"%s: %w (PostgreSQL code %s)",
		operation,
		ErrRepositoryFailure,
		err.Code,
	)
}

func scanUser(row pgx.Row) (User, error) {
	var (
		id     string
		status string
		user   User
	)
	if err := row.Scan(
		&id,
		&user.Email,
		&user.NormalizedEmail,
		&status,
		&user.StatusChangedAt,
		&user.EmailVerifiedAt,
		&user.CreatedAt,
		&user.UpdatedAt,
	); err != nil {
		return User{}, err
	}

	user.ID = UserID(id)
	user.Status = UserStatus(status)
	if err := user.Validate(); err != nil {
		return User{}, fmt.Errorf("decode identity user: %w", err)
	}
	return user, nil
}

func scanCredential(row pgx.Row) (Credential, error) {
	var (
		id                string
		userID            string
		kind              string
		passwordAlgorithm string
		passwordHash      string
		status            string
		credential        Credential
	)
	if err := row.Scan(
		&id,
		&userID,
		&kind,
		&passwordAlgorithm,
		&passwordHash,
		&status,
		&credential.MustChangeAtNextLogin,
		&credential.LastVerifiedAt,
		&credential.RevokedAt,
		&credential.CreatedAt,
		&credential.UpdatedAt,
	); err != nil {
		return Credential{}, err
	}

	hash, err := NewPasswordHash(passwordHash)
	if err != nil {
		return Credential{}, fmt.Errorf("decode identity credential: %w", err)
	}
	credential.ID = CredentialID(id)
	credential.UserID = UserID(userID)
	credential.Kind = CredentialKind(kind)
	credential.PasswordAlgorithm = PasswordAlgorithm(passwordAlgorithm)
	credential.PasswordHash = hash
	credential.Status = CredentialStatus(status)
	if err := credential.Validate(); err != nil {
		return Credential{}, fmt.Errorf("decode identity credential: %w", err)
	}
	return credential, nil
}

func scanRole(row pgx.Row) (Role, error) {
	var id string
	var role Role
	if err := row.Scan(
		&id,
		&role.Key,
		&role.Name,
		&role.Description,
		&role.System,
		&role.CreatedAt,
		&role.UpdatedAt,
	); err != nil {
		return Role{}, err
	}
	role.ID = RoleID(id)
	if err := role.Validate(); err != nil {
		return Role{}, fmt.Errorf("decode identity role: %w", err)
	}
	return role, nil
}

func scanPermission(row pgx.Row) (Permission, error) {
	var id string
	var permission Permission
	if err := row.Scan(
		&id,
		&permission.Key,
		&permission.Name,
		&permission.Description,
		&permission.CreatedAt,
		&permission.UpdatedAt,
	); err != nil {
		return Permission{}, err
	}
	permission.ID = PermissionID(id)
	if err := permission.Validate(); err != nil {
		return Permission{}, fmt.Errorf("decode identity permission: %w", err)
	}
	return permission, nil
}

func scanRolePermission(row pgx.Row) (RolePermission, error) {
	var roleID, permissionID string
	var grant RolePermission
	if err := row.Scan(&roleID, &permissionID, &grant.GrantedAt); err != nil {
		return RolePermission{}, err
	}
	grant.RoleID = RoleID(roleID)
	grant.PermissionID = PermissionID(permissionID)
	if err := grant.Validate(); err != nil {
		return RolePermission{}, fmt.Errorf("decode identity role permission: %w", err)
	}
	return grant, nil
}

func scanRoleAssignment(row pgx.Row) (RoleAssignment, error) {
	var id, userID, roleID string
	var grantedBy *string
	var assignment RoleAssignment
	if err := row.Scan(
		&id,
		&userID,
		&roleID,
		&grantedBy,
		&assignment.GrantedAt,
		&assignment.ExpiresAt,
		&assignment.RevokedAt,
	); err != nil {
		return RoleAssignment{}, err
	}
	assignment.ID = RoleAssignmentID(id)
	assignment.UserID = UserID(userID)
	assignment.RoleID = RoleID(roleID)
	if grantedBy != nil {
		value := UserID(*grantedBy)
		assignment.GrantedBy = &value
	}
	if err := assignment.Validate(); err != nil {
		return RoleAssignment{}, fmt.Errorf("decode identity role assignment: %w", err)
	}
	return assignment, nil
}

func scanOneTimeSecret(row pgx.Row) (OneTimeSecret, error) {
	var id, userID, purpose, status string
	var digestBytes []byte
	var revocationReason *string
	var secret OneTimeSecret
	if err := row.Scan(
		&id,
		&userID,
		&purpose,
		&digestBytes,
		&status,
		&secret.ConsumedAt,
		&secret.RevokedAt,
		&revocationReason,
		&secret.ExpiresAt,
		&secret.CreatedAt,
		&secret.UpdatedAt,
	); err != nil {
		return OneTimeSecret{}, err
	}
	digest, err := NewSecretDigest(digestBytes)
	clear(digestBytes)
	if err != nil {
		return OneTimeSecret{}, fmt.Errorf("decode identity one-time secret: %w", err)
	}
	secret.ID = OneTimeSecretID(id)
	secret.UserID = UserID(userID)
	secret.Purpose = OneTimeSecretPurpose(purpose)
	secret.Digest = digest
	secret.Status = OneTimeSecretStatus(status)
	if revocationReason != nil {
		secret.RevocationReason = *revocationReason
	}
	if err := secret.Validate(); err != nil {
		return OneTimeSecret{}, fmt.Errorf("decode identity one-time secret: %w", err)
	}
	return secret, nil
}
