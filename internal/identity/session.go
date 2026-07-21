package identity

import (
	"net/netip"
	"time"
)

const maxUserAgentLength = 512

type SessionFamilyStatus string

const (
	SessionFamilyStatusActive  SessionFamilyStatus = "active"
	SessionFamilyStatusRevoked SessionFamilyStatus = "revoked"
)

type SessionFamily struct {
	ID               SessionFamilyID
	UserID           UserID
	Status           SessionFamilyStatus
	RevocationReason string
	RevokedAt        *time.Time
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

func NewSessionFamily(
	id SessionFamilyID,
	userID UserID,
	createdAt time.Time,
) (SessionFamily, error) {
	family := SessionFamily{
		ID:        id,
		UserID:    userID,
		Status:    SessionFamilyStatusActive,
		CreatedAt: createdAt,
		UpdatedAt: createdAt,
	}
	if err := family.Validate(); err != nil {
		return SessionFamily{}, err
	}
	return family, nil
}

func (family SessionFamily) Validate() error {
	if err := validateSessionFamilyID(family.ID); err != nil {
		return err
	}
	if err := validateUserID(family.UserID); err != nil {
		return err
	}
	if !family.Status.valid() {
		return invalidField("session_family_status", "is unsupported")
	}
	if err := validateTimeline(family.CreatedAt, family.UpdatedAt); err != nil {
		return err
	}
	if family.Status == SessionFamilyStatusActive {
		if family.RevokedAt != nil || family.RevocationReason != "" {
			return invalidField(
				"session_family_status",
				"conflicts with revocation fields",
			)
		}
		return nil
	}
	if family.RevokedAt == nil {
		return invalidField("revoked_at", "is required for a revoked family")
	}
	if family.RevokedAt.Before(family.CreatedAt) ||
		family.RevokedAt.After(family.UpdatedAt) {
		return invalidField("revoked_at", "must be within the model timeline")
	}
	if err := validateReason("revocation_reason", family.RevocationReason); err != nil {
		return err
	}
	return nil
}

func (status SessionFamilyStatus) valid() bool {
	return status == SessionFamilyStatusActive ||
		status == SessionFamilyStatusRevoked
}

type SessionStatus string

const (
	SessionStatusActive     SessionStatus = "active"
	SessionStatusSuperseded SessionStatus = "superseded"
	SessionStatusRevoked    SessionStatus = "revoked"
)

type Session struct {
	ID                    SessionID
	FamilyID              SessionFamilyID
	UserID                UserID
	AuthenticatedBy       CredentialID
	SecretDigest          SecretDigest
	CSRFSecretDigest      SecretDigest
	Status                SessionStatus
	ClientIP              string
	UserAgent             string
	LastSeenAt            time.Time
	IdleExpiresAt         time.Time
	AbsoluteExpiresAt     time.Time
	SupersededAt          *time.Time
	SupersededBySessionID *SessionID
	RevokedAt             *time.Time
	RevocationReason      string
	CreatedAt             time.Time
	UpdatedAt             time.Time
}

type NewSessionParams struct {
	ID                SessionID
	FamilyID          SessionFamilyID
	UserID            UserID
	AuthenticatedBy   CredentialID
	SecretDigest      SecretDigest
	CSRFSecretDigest  SecretDigest
	ClientIP          string
	UserAgent         string
	CreatedAt         time.Time
	IdleExpiresAt     time.Time
	AbsoluteExpiresAt time.Time
}

func NewSession(params NewSessionParams) (Session, error) {
	session := Session{
		ID:                params.ID,
		FamilyID:          params.FamilyID,
		UserID:            params.UserID,
		AuthenticatedBy:   params.AuthenticatedBy,
		SecretDigest:      params.SecretDigest,
		CSRFSecretDigest:  params.CSRFSecretDigest,
		Status:            SessionStatusActive,
		ClientIP:          params.ClientIP,
		UserAgent:         params.UserAgent,
		LastSeenAt:        params.CreatedAt,
		IdleExpiresAt:     params.IdleExpiresAt,
		AbsoluteExpiresAt: params.AbsoluteExpiresAt,
		CreatedAt:         params.CreatedAt,
		UpdatedAt:         params.CreatedAt,
	}
	if err := session.Validate(); err != nil {
		return Session{}, err
	}
	return session, nil
}

func (session Session) Validate() error {
	if err := validateSessionID(session.ID); err != nil {
		return err
	}
	if err := validateSessionFamilyID(session.FamilyID); err != nil {
		return err
	}
	if err := validateUserID(session.UserID); err != nil {
		return err
	}
	if err := validateCredentialID(session.AuthenticatedBy); err != nil {
		return invalidField("authenticated_by", "must be a canonical UUID")
	}
	if session.SecretDigest.empty() {
		return invalidField("secret_digest", "is required")
	}
	if session.CSRFSecretDigest.empty() {
		return invalidField("csrf_secret_digest", "is required")
	}
	if session.SecretDigest == session.CSRFSecretDigest {
		return invalidField(
			"csrf_secret_digest",
			"must differ from secret_digest",
		)
	}
	if !session.Status.valid() {
		return invalidField("session_status", "is unsupported")
	}
	if err := validateTimeline(session.CreatedAt, session.UpdatedAt); err != nil {
		return err
	}
	if session.LastSeenAt.Before(session.CreatedAt) ||
		session.LastSeenAt.After(session.UpdatedAt) {
		return invalidField("last_seen_at", "must be within the model timeline")
	}
	if !session.IdleExpiresAt.After(session.LastSeenAt) {
		return invalidField("idle_expires_at", "must follow last_seen_at")
	}
	if !session.AbsoluteExpiresAt.After(session.CreatedAt) {
		return invalidField("absolute_expires_at", "must follow created_at")
	}
	if session.IdleExpiresAt.After(session.AbsoluteExpiresAt) {
		return invalidField(
			"idle_expires_at",
			"must not follow absolute_expires_at",
		)
	}
	if err := validateClientMetadata(session.ClientIP, session.UserAgent); err != nil {
		return err
	}
	return session.validateStatusFields()
}

func validateClientMetadata(clientIP string, userAgent string) error {
	if clientIP != "" {
		address, err := netip.ParseAddr(clientIP)
		if err != nil || address.String() != clientIP {
			return invalidField("client_ip", "must be a canonical IP address")
		}
	}
	if len(userAgent) > maxUserAgentLength {
		return invalidField("user_agent", "is too long")
	}
	return nil
}

func (session Session) validateStatusFields() error {
	switch session.Status {
	case SessionStatusActive:
		if session.SupersededAt != nil ||
			session.SupersededBySessionID != nil ||
			session.RevokedAt != nil ||
			session.RevocationReason != "" {
			return invalidField("session_status", "conflicts with terminal fields")
		}
	case SessionStatusSuperseded:
		if session.SupersededAt == nil || session.SupersededBySessionID == nil {
			return invalidField(
				"superseded_at",
				"and superseded_by_session_id are required",
			)
		}
		if session.RevokedAt != nil || session.RevocationReason != "" {
			return invalidField("session_status", "conflicts with revocation fields")
		}
		if err := validateSessionID(*session.SupersededBySessionID); err != nil {
			return invalidField(
				"superseded_by_session_id",
				"must be a canonical UUID",
			)
		}
		if *session.SupersededBySessionID == session.ID {
			return invalidField(
				"superseded_by_session_id",
				"must identify a replacement session",
			)
		}
		if session.SupersededAt.Before(session.CreatedAt) ||
			session.SupersededAt.After(session.UpdatedAt) {
			return invalidField(
				"superseded_at",
				"must be within the model timeline",
			)
		}
	case SessionStatusRevoked:
		if session.RevokedAt == nil {
			return invalidField("revoked_at", "is required for a revoked session")
		}
		if session.RevokedAt.Before(session.CreatedAt) ||
			session.RevokedAt.After(session.UpdatedAt) {
			return invalidField("revoked_at", "must be within the model timeline")
		}
		if err := validateReason(
			"revocation_reason",
			session.RevocationReason,
		); err != nil {
			return err
		}
		if session.SupersededAt != nil || session.SupersededBySessionID != nil {
			return invalidField("session_status", "conflicts with supersession fields")
		}
	}
	return nil
}

func (status SessionStatus) valid() bool {
	switch status {
	case SessionStatusActive, SessionStatusSuperseded, SessionStatusRevoked:
		return true
	default:
		return false
	}
}

func (session Session) UsableAt(at time.Time) bool {
	if session.Status != SessionStatusActive || at.IsZero() ||
		at.Before(session.CreatedAt) {
		return false
	}
	return at.Before(session.IdleExpiresAt) &&
		at.Before(session.AbsoluteExpiresAt)
}
