package identity

type UserID string
type CredentialID string
type RoleID string
type PermissionID string
type RoleAssignmentID string
type SessionFamilyID string
type SessionID string
type OneTimeSecretID string

func validateUserID(value UserID) error {
	return validateUUID("user_id", string(value))
}

func validateCredentialID(value CredentialID) error {
	return validateUUID("credential_id", string(value))
}

func validateRoleID(value RoleID) error {
	return validateUUID("role_id", string(value))
}

func validatePermissionID(value PermissionID) error {
	return validateUUID("permission_id", string(value))
}

func validateRoleAssignmentID(value RoleAssignmentID) error {
	return validateUUID("role_assignment_id", string(value))
}

func validateSessionFamilyID(value SessionFamilyID) error {
	return validateUUID("session_family_id", string(value))
}

func validateSessionID(value SessionID) error {
	return validateUUID("session_id", string(value))
}

func validateOneTimeSecretID(value OneTimeSecretID) error {
	return validateUUID("one_time_secret_id", string(value))
}
