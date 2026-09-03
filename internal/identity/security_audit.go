package identity

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
)

const (
	SecurityAuditEventType = "identity.security.recorded.v1"

	securityEventSource           = "identity"
	securityAnonymousSubject      = "identity:anonymous"
	passwordChangedEventType      = "identity.password.changed.v1"
	emailVerifiedEventType        = "identity.user.email_verified.v1"
	userRoleChangedEventType      = "identity.user.role_changed.v1"
	securityAuditEventVersion     = 1
	securityAuditReasonMaxLength  = 64
	securityAuditOperationMaxSize = 64
)

type SecurityOperation string

const (
	SecurityOperationLogin                    SecurityOperation = "login"
	SecurityOperationSessionRefresh           SecurityOperation = "session_refresh"
	SecurityOperationSessionLogout            SecurityOperation = "session_logout"
	SecurityOperationSessionReplay            SecurityOperation = "session_replay"
	SecurityOperationFirstLoginPasswordChange SecurityOperation = "first_login_password_change"
	SecurityOperationPasswordResetRequest     SecurityOperation = "password_reset_request"
	SecurityOperationPasswordResetConfirm     SecurityOperation = "password_reset_confirm"
	SecurityOperationPasswordSetupIssue       SecurityOperation = "password_setup_issue"
	SecurityOperationPasswordSetupConfirm     SecurityOperation = "password_setup_confirm"
	SecurityOperationEmailVerificationRequest SecurityOperation = "email_verification_request"
	SecurityOperationEmailVerificationConfirm SecurityOperation = "email_verification_confirm"
	SecurityOperationInvitationIssue          SecurityOperation = "invitation_issue"
	SecurityOperationInvitationAccept         SecurityOperation = "invitation_accept"
	SecurityOperationInvitationRevoke         SecurityOperation = "invitation_revoke"
	SecurityOperationStaffAccessGrant         SecurityOperation = "staff_access_grant"
	SecurityOperationStaffAccessRevoke        SecurityOperation = "staff_access_revoke"
	SecurityOperationSessionVerify            SecurityOperation = "session_verify"
	SecurityOperationCSRFVerify               SecurityOperation = "csrf_verify"
)

type SecurityOutcome string

const (
	SecurityOutcomeSuccess  SecurityOutcome = "success"
	SecurityOutcomeFailure  SecurityOutcome = "failure"
	SecurityOutcomeDetected SecurityOutcome = "detected"
)

const (
	SecurityReasonAuthenticated            = "authenticated"
	SecurityReasonInvalidCredentials       = "invalid_credentials"
	SecurityReasonSessionRotated           = "session_rotated"
	SecurityReasonSessionRevoked           = "session_revoked"
	SecurityReasonRefreshReplay            = "refresh_replay"
	SecurityReasonPasswordChanged          = "password_changed"
	SecurityReasonRecoveryIssued           = "recovery_issued"
	SecurityReasonRequestAccepted          = "request_accepted"
	SecurityReasonEmailVerified            = "email_verified"
	SecurityReasonInvitationIssued         = "invitation_issued"
	SecurityReasonInvitationAccepted       = "invitation_accepted"
	SecurityReasonInvitationRevoked        = "invitation_revoked"
	SecurityReasonStaffAccessGranted       = "staff_access_granted"
	SecurityReasonStaffAccessRevoked       = "staff_access_revoked"
	SecurityReasonInvalidSession           = "invalid_session"
	SecurityReasonInvalidCSRF              = "invalid_csrf"
	SecurityReasonCSRFMissing              = "csrf_missing"
	SecurityReasonOriginDenied             = "origin_denied"
	SecurityReasonInvalidInvitation        = "invalid_invitation"
	SecurityReasonInvalidPasswordReset     = "invalid_password_reset"
	SecurityReasonInvalidPasswordSetup     = "invalid_password_setup"
	SecurityReasonInvalidEmailVerification = "invalid_email_verification"
	SecurityReasonForbidden                = "forbidden"
	SecurityReasonConflict                 = "conflict"
	SecurityReasonCapacity                 = "capacity"
	SecurityReasonValidation               = "validation"
	SecurityReasonUnavailable              = "unavailable"
	SecurityReasonUnexpected               = "unexpected"
)

// SecurityAuditRecord is deliberately limited to stable identifiers, bounded
// client metadata, and allow-listed operation/outcome values. It has no fields
// for email addresses, credentials, hashes, session secrets, CSRF values, or
// one-time tokens, so those values cannot accidentally enter the outbox.
type SecurityAuditRecord struct {
	Operation        SecurityOperation `json:"operation"`
	Outcome          SecurityOutcome   `json:"outcome"`
	Reason           string            `json:"reason"`
	ActorID          *UserID           `json:"actorId,omitempty"`
	UserID           *UserID           `json:"userId,omitempty"`
	CredentialID     *CredentialID     `json:"credentialId,omitempty"`
	SessionID        *SessionID        `json:"sessionId,omitempty"`
	SessionFamilyID  *SessionFamilyID  `json:"sessionFamilyId,omitempty"`
	InvitationID     *OneTimeSecretID  `json:"invitationId,omitempty"`
	RoleID           *RoleID           `json:"roleId,omitempty"`
	PermissionID     *PermissionID     `json:"permissionId,omitempty"`
	RoleAssignmentID *RoleAssignmentID `json:"roleAssignmentId,omitempty"`
	ClientIP         string            `json:"clientIp,omitempty"`
	UserAgent        string            `json:"userAgent,omitempty"`
	RevokedSessions  int64             `json:"revokedSessions,omitempty"`
	HashUpgraded     bool              `json:"hashUpgraded,omitempty"`
	OccurredAt       time.Time         `json:"occurredAt"`
}

func (record SecurityAuditRecord) Validate() error {
	if !validSecurityOperation(record.Operation) {
		return invalidField("security_operation", "is unsupported")
	}
	if record.Outcome != SecurityOutcomeSuccess &&
		record.Outcome != SecurityOutcomeFailure &&
		record.Outcome != SecurityOutcomeDetected {
		return invalidField("security_outcome", "is unsupported")
	}
	reason := strings.TrimSpace(record.Reason)
	if reason == "" || len(reason) > securityAuditReasonMaxLength ||
		reason != record.Reason || !validSecurityReason(reason) {
		return invalidField("security_reason", "is invalid")
	}
	if err := validateOptionalSecurityIDs(record); err != nil {
		return err
	}
	if err := validateClientMetadata(record.ClientIP, record.UserAgent); err != nil {
		return err
	}
	if record.RevokedSessions < 0 {
		return invalidField("revoked_sessions", "must not be negative")
	}
	return validateTime("occurred_at", record.OccurredAt)
}

func validSecurityReason(reason string) bool {
	switch reason {
	case SecurityReasonAuthenticated,
		SecurityReasonInvalidCredentials,
		SecurityReasonSessionRotated,
		SecurityReasonSessionRevoked,
		SecurityReasonRefreshReplay,
		SecurityReasonPasswordChanged,
		SecurityReasonRecoveryIssued,
		SecurityReasonRequestAccepted,
		SecurityReasonEmailVerified,
		SecurityReasonInvitationIssued,
		SecurityReasonInvitationAccepted,
		SecurityReasonInvitationRevoked,
		SecurityReasonStaffAccessGranted,
		SecurityReasonStaffAccessRevoked,
		SecurityReasonInvalidSession,
		SecurityReasonInvalidCSRF,
		SecurityReasonCSRFMissing,
		SecurityReasonOriginDenied,
		SecurityReasonInvalidInvitation,
		SecurityReasonInvalidPasswordReset,
		SecurityReasonInvalidPasswordSetup,
		SecurityReasonInvalidEmailVerification,
		SecurityReasonForbidden,
		SecurityReasonConflict,
		SecurityReasonCapacity,
		SecurityReasonValidation,
		SecurityReasonUnavailable,
		SecurityReasonUnexpected:
		return true
	default:
		return false
	}
}

func validSecurityOperation(operation SecurityOperation) bool {
	if len(operation) == 0 || len(operation) > securityAuditOperationMaxSize {
		return false
	}
	switch operation {
	case SecurityOperationLogin,
		SecurityOperationSessionRefresh,
		SecurityOperationSessionLogout,
		SecurityOperationSessionReplay,
		SecurityOperationFirstLoginPasswordChange,
		SecurityOperationPasswordResetRequest,
		SecurityOperationPasswordResetConfirm,
		SecurityOperationPasswordSetupIssue,
		SecurityOperationPasswordSetupConfirm,
		SecurityOperationEmailVerificationRequest,
		SecurityOperationEmailVerificationConfirm,
		SecurityOperationInvitationIssue,
		SecurityOperationInvitationAccept,
		SecurityOperationInvitationRevoke,
		SecurityOperationStaffAccessGrant,
		SecurityOperationStaffAccessRevoke,
		SecurityOperationSessionVerify,
		SecurityOperationCSRFVerify:
		return true
	default:
		return false
	}
}

func validateOptionalSecurityIDs(record SecurityAuditRecord) error {
	validators := []struct {
		present bool
		err     func() error
	}{
		{record.ActorID != nil, func() error { return validateUserID(*record.ActorID) }},
		{record.UserID != nil, func() error { return validateUserID(*record.UserID) }},
		{record.CredentialID != nil, func() error { return validateCredentialID(*record.CredentialID) }},
		{record.SessionID != nil, func() error { return validateSessionID(*record.SessionID) }},
		{record.SessionFamilyID != nil, func() error { return validateSessionFamilyID(*record.SessionFamilyID) }},
		{record.InvitationID != nil, func() error { return validateOneTimeSecretID(*record.InvitationID) }},
		{record.RoleID != nil, func() error { return validateRoleID(*record.RoleID) }},
		{record.PermissionID != nil, func() error { return validatePermissionID(*record.PermissionID) }},
		{record.RoleAssignmentID != nil, func() error { return validateRoleAssignmentID(*record.RoleAssignmentID) }},
	}
	for _, validator := range validators {
		if validator.present {
			if err := validator.err(); err != nil {
				return err
			}
		}
	}
	return nil
}

func enqueueSecurityAudit(
	ctx context.Context,
	tx database.Transaction,
	record SecurityAuditRecord,
) error {
	if err := record.Validate(); err != nil {
		return err
	}
	return enqueueIdentityEvent(
		ctx,
		tx,
		SecurityAuditEventType,
		securityAuditSubject(record.UserID),
		record.OccurredAt,
		record,
	)
}

func enqueueIdentityEvent(
	ctx context.Context,
	tx database.Transaction,
	eventType string,
	subject string,
	occurredAt time.Time,
	payload any,
) error {
	encoded, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("encode identity event: %w", err)
	}
	if _, err := outbox.NewRepository(tx).Enqueue(ctx, outbox.Event{
		Type:       eventType,
		Version:    securityAuditEventVersion,
		Source:     securityEventSource,
		Subject:    subject,
		Payload:    encoded,
		OccurredAt: occurredAt,
	}); err != nil {
		return fmt.Errorf("enqueue identity event: %w", err)
	}
	return nil
}

func securityAuditSubject(userID *UserID) string {
	if userID == nil {
		return securityAnonymousSubject
	}
	return string(*userID)
}

type passwordChangedPayload struct {
	UserID          UserID       `json:"userId"`
	CredentialID    CredentialID `json:"credentialId"`
	Reason          string       `json:"reason"`
	RevokedSessions int64        `json:"revokedSessions"`
}

type emailVerifiedPayload struct {
	UserID UserID `json:"userId"`
}

type userRoleChangedPayload struct {
	UserID     UserID           `json:"userId"`
	RoleID     RoleID           `json:"roleId"`
	GrantedBy  *UserID          `json:"grantedBy,omitempty"`
	Assignment RoleAssignmentID `json:"assignmentId"`
	Change     string           `json:"change"`
}
