package identity

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/jackc/pgx/v5"
)

const SessionRevocationReasonRefreshReplay = "refresh_replay"

const SessionRevocationReasonPasswordChanged = "password_changed"

const SessionRevocationReasonPasswordReset = "password_reset"

// SessionDatabase is the PostgreSQL capability required by durable session
// operations. The shared database pool satisfies it.
type SessionDatabase interface {
	database.DBTX
	WithinTransaction(
		ctx context.Context,
		fn func(tx database.Transaction) error,
	) error
}

type SessionRepository struct {
	db      SessionDatabase
	secrets *SessionSecretGenerator
}

type CreateSessionParams struct {
	FamilyID          SessionFamilyID
	SessionID         SessionID
	UserID            UserID
	AuthenticatedBy   CredentialID
	ClientIP          string
	UserAgent         string
	CreatedAt         time.Time
	IdleExpiresAt     time.Time
	AbsoluteExpiresAt time.Time
}

type CreatedSession struct {
	Family     SessionFamily
	Session    Session
	Secret     SessionSecret
	CSRFSecret CSRFSecret
}

type RotateSessionParams struct {
	CurrentSecret        SessionSecret
	ReplacementSessionID SessionID
	RotatedAt            time.Time
	IdleExpiresAt        time.Time
	ClientIP             string
	UserAgent            string
}

type lockedSession struct {
	session          Session
	family           SessionFamily
	userStatus       UserStatus
	credentialStatus CredentialStatus
}

func NewSessionRepository(db SessionDatabase) *SessionRepository {
	return &SessionRepository{
		db:      db,
		secrets: NewSessionSecretGenerator(),
	}
}

func (repository *SessionRepository) Create(
	ctx context.Context,
	params CreateSessionParams,
) (CreatedSession, error) {
	if err := repository.available(); err != nil {
		return CreatedSession{}, err
	}
	result, err := repository.prepareSession(params)
	if err != nil {
		result.clearSecrets()
		return CreatedSession{}, err
	}
	err = repository.db.WithinTransaction(
		ctx,
		func(tx database.Transaction) error {
			return storeCreatedSession(ctx, tx, &result)
		},
	)
	if err != nil {
		result.clearSecrets()
		return CreatedSession{}, err
	}
	return result, nil
}

// CreateInTransaction lets the login use case atomically combine credential
// migration, session creation, and later outbox writes in one transaction.
func (repository *SessionRepository) CreateInTransaction(
	ctx context.Context,
	tx database.Transaction,
	params CreateSessionParams,
) (CreatedSession, error) {
	if err := repository.available(); err != nil {
		return CreatedSession{}, err
	}
	if tx == nil {
		return CreatedSession{}, ErrRepositoryUnavailable
	}
	result, err := repository.prepareSession(params)
	if err != nil {
		return CreatedSession{}, err
	}
	if err := storeCreatedSession(ctx, tx, &result); err != nil {
		result.clearSecrets()
		return CreatedSession{}, err
	}
	return result, nil
}

func (repository *SessionRepository) prepareSession(
	params CreateSessionParams,
) (CreatedSession, error) {
	family, err := NewSessionFamily(params.FamilyID, params.UserID, params.CreatedAt)
	if err != nil {
		return CreatedSession{}, err
	}
	secret, csrfSecret, err := repository.secrets.Generate()
	if err != nil {
		return CreatedSession{}, err
	}
	defer clear(secret.value[:])
	defer clear(csrfSecret.value[:])
	secretDigest, err := secret.Digest()
	if err != nil {
		return CreatedSession{}, err
	}
	csrfDigest, err := csrfSecret.Digest()
	if err != nil {
		return CreatedSession{}, err
	}
	session, err := NewSession(NewSessionParams{
		ID:                params.SessionID,
		FamilyID:          params.FamilyID,
		UserID:            params.UserID,
		AuthenticatedBy:   params.AuthenticatedBy,
		SecretDigest:      secretDigest,
		CSRFSecretDigest:  csrfDigest,
		ClientIP:          params.ClientIP,
		UserAgent:         params.UserAgent,
		CreatedAt:         params.CreatedAt,
		IdleExpiresAt:     params.IdleExpiresAt,
		AbsoluteExpiresAt: params.AbsoluteExpiresAt,
	})
	if err != nil {
		return CreatedSession{}, err
	}
	return CreatedSession{
		Family:     family,
		Session:    session,
		Secret:     secret,
		CSRFSecret: csrfSecret,
	}, nil
}

func storeCreatedSession(
	ctx context.Context,
	tx database.Transaction,
	result *CreatedSession,
) error {
	if err := requireActiveSessionSubject(
		ctx,
		tx,
		result.Session.UserID,
		result.Session.AuthenticatedBy,
		result.Session.CreatedAt,
	); err != nil {
		return err
	}
	storedFamily, err := insertSessionFamily(ctx, tx, result.Family)
	if err != nil {
		return err
	}
	storedSession, err := insertSession(ctx, tx, result.Session)
	if err != nil {
		return err
	}
	result.Family = storedFamily
	result.Session = storedSession
	return nil
}

func requireActiveSessionSubject(
	ctx context.Context,
	tx database.Transaction,
	userID UserID,
	credentialID CredentialID,
	createdAt time.Time,
) error {
	var active bool
	err := tx.QueryRow(
		ctx,
		`SELECT EXISTS (
		    SELECT 1
		    FROM auth.users AS u
		    JOIN auth.credentials AS c
		      ON c.user_id = u.id
		    WHERE u.id = $1::uuid
		      AND c.id = $2::uuid
		      AND u.status = 'active'
		      AND c.status = 'active'
		      AND u.created_at <= $3
		      AND c.created_at <= $3
		 )`,
		userID,
		credentialID,
		createdAt,
	).Scan(&active)
	if err != nil {
		return mapSessionReadError("verify identity session subject", err)
	}
	if !active {
		return ErrSessionSubjectNotActive
	}
	return nil
}

func (repository *SessionRepository) Verify(
	ctx context.Context,
	secret SessionSecret,
	at time.Time,
) (Session, error) {
	if err := repository.available(); err != nil {
		return Session{}, err
	}
	if err := validateTime("verified_at", at); err != nil {
		return Session{}, err
	}
	digest, err := secret.Digest()
	if err != nil {
		return Session{}, err
	}
	digestBytes := digest.Bytes()
	defer clear(digestBytes)

	session, err := scanSession(repository.db.QueryRow(
		ctx,
		`SELECT `+sessionProjection("s")+`
		 FROM auth.sessions AS s
		 JOIN auth.session_families AS f
		   ON f.id = s.family_id AND f.user_id = s.user_id
		 JOIN auth.users AS u ON u.id = s.user_id
		 JOIN auth.credentials AS c
		   ON c.id = s.authenticated_by AND c.user_id = s.user_id
		 WHERE s.secret_digest = $1
		   AND s.status = 'active'
		   AND f.status = 'active'
		   AND u.status = 'active'
		   AND c.status = 'active'
		   AND $2 >= s.created_at
		   AND $2 < s.idle_expires_at
		   AND $2 < s.absolute_expires_at`,
		digestBytes,
		at,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrSessionNotUsable
	}
	if err != nil {
		return Session{}, mapSessionReadError("verify identity session", err)
	}
	return session, nil
}

// VerifyAndRecordActivity performs authoritative verification and coalesces
// idle-deadline writes. The current idle window is preserved, while the
// absolute deadline can never be extended.
func (repository *SessionRepository) VerifyAndRecordActivity(
	ctx context.Context,
	secret SessionSecret,
	at time.Time,
	minimumUpdateInterval time.Duration,
) (Session, error) {
	return repository.verifyAndRecordActivity(
		ctx,
		secret,
		nil,
		at,
		minimumUpdateInterval,
	)
}

// VerifyBrowserMutationAndRecordActivity validates the independent CSRF
// secret while the durable session row is locked, then records activity only
// after both credentials pass. A rejected CSRF attempt therefore cannot keep
// an idle session alive.
func (repository *SessionRepository) VerifyBrowserMutationAndRecordActivity(
	ctx context.Context,
	secret SessionSecret,
	csrfSecret CSRFSecret,
	at time.Time,
	minimumUpdateInterval time.Duration,
) (Session, error) {
	if csrfSecret.empty() {
		return Session{}, ErrInvalidCSRF
	}
	return repository.verifyAndRecordActivity(
		ctx,
		secret,
		&csrfSecret,
		at,
		minimumUpdateInterval,
	)
}

func (repository *SessionRepository) verifyAndRecordActivity(
	ctx context.Context,
	secret SessionSecret,
	csrfSecret *CSRFSecret,
	at time.Time,
	minimumUpdateInterval time.Duration,
) (Session, error) {
	if err := repository.available(); err != nil {
		return Session{}, err
	}
	if err := validateTime("verified_at", at); err != nil {
		return Session{}, err
	}
	if minimumUpdateInterval < 0 {
		return Session{}, invalidField(
			"minimum_activity_update_interval",
			"must not be negative",
		)
	}
	digest, err := secret.Digest()
	if err != nil {
		return Session{}, err
	}

	var verified Session
	err = repository.db.WithinTransaction(
		ctx,
		func(tx database.Transaction) error {
			current, lockErr := lockSessionByDigest(ctx, tx, digest)
			if lockErr != nil {
				return lockErr
			}
			if current.family.Status != SessionFamilyStatusActive ||
				current.session.Status != SessionStatusActive ||
				current.userStatus != UserStatusActive ||
				current.credentialStatus != CredentialStatusActive ||
				!current.session.UsableAt(at) {
				return ErrSessionNotUsable
			}
			if csrfSecret != nil &&
				!csrfSecret.MatchesDigest(current.session.CSRFSecretDigest) {
				return ErrInvalidCSRF
			}
			verified = current.session
			if at.Sub(current.session.LastSeenAt) < minimumUpdateInterval {
				return nil
			}

			idleWindow := current.session.IdleExpiresAt.Sub(
				current.session.LastSeenAt,
			)
			idleExpiresAt := at.Add(idleWindow)
			if idleExpiresAt.After(current.session.AbsoluteExpiresAt) {
				idleExpiresAt = current.session.AbsoluteExpiresAt
			}
			updated, updateErr := recordSessionActivity(
				ctx,
				tx,
				current.session,
				at,
				idleExpiresAt,
			)
			if updateErr != nil {
				return updateErr
			}
			verified = updated
			return nil
		},
	)
	if err != nil {
		return Session{}, err
	}
	return verified, nil
}

func (repository *SessionRepository) FindByID(
	ctx context.Context,
	id SessionID,
) (Session, error) {
	if err := repository.available(); err != nil {
		return Session{}, err
	}
	if err := validateSessionID(id); err != nil {
		return Session{}, err
	}
	session, err := scanSession(repository.db.QueryRow(
		ctx,
		`SELECT `+sessionProjection("s")+`
		 FROM auth.sessions AS s
		 WHERE s.id = $1::uuid`,
		id,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrSessionNotFound
	}
	if err != nil {
		return Session{}, mapSessionReadError("find identity session by ID", err)
	}
	return session, nil
}

func (repository *SessionRepository) Rotate(
	ctx context.Context,
	params RotateSessionParams,
) (CreatedSession, error) {
	if err := repository.available(); err != nil {
		return CreatedSession{}, err
	}
	if err := validateSessionID(params.ReplacementSessionID); err != nil {
		return CreatedSession{}, err
	}
	if err := validateTime("rotated_at", params.RotatedAt); err != nil {
		return CreatedSession{}, err
	}
	currentDigest, err := params.CurrentSecret.Digest()
	if err != nil {
		return CreatedSession{}, err
	}
	replacementSecret, replacementCSRF, err := repository.secrets.Generate()
	if err != nil {
		return CreatedSession{}, err
	}
	defer clear(replacementSecret.value[:])
	defer clear(replacementCSRF.value[:])
	replacementDigest, err := replacementSecret.Digest()
	if err != nil {
		return CreatedSession{}, err
	}
	replacementCSRFDigest, err := replacementCSRF.Digest()
	if err != nil {
		return CreatedSession{}, err
	}

	var result CreatedSession
	replayDetected := false
	err = repository.db.WithinTransaction(
		ctx,
		func(tx database.Transaction) error {
			current, lockErr := lockSessionByDigest(ctx, tx, currentDigest)
			if lockErr != nil {
				return lockErr
			}
			if current.family.Status != SessionFamilyStatusActive {
				return ErrSessionNotUsable
			}
			if params.RotatedAt.Before(current.session.UpdatedAt) {
				return invalidField(
					"rotated_at",
					"must not precede the current session state",
				)
			}
			if current.session.Status == SessionStatusSuperseded {
				if revokeErr := revokeLockedFamily(
					ctx,
					tx,
					current.family,
					params.RotatedAt,
					SessionRevocationReasonRefreshReplay,
				); revokeErr != nil {
					return revokeErr
				}
				record := SecurityAuditRecord{
					Operation:       SecurityOperationSessionReplay,
					Outcome:         SecurityOutcomeDetected,
					Reason:          SecurityReasonRefreshReplay,
					UserID:          &current.session.UserID,
					CredentialID:    &current.session.AuthenticatedBy,
					SessionID:       &current.session.ID,
					SessionFamilyID: &current.session.FamilyID,
					ClientIP:        params.ClientIP,
					UserAgent:       params.UserAgent,
					OccurredAt:      params.RotatedAt,
				}
				if revokeErr := enqueueSecurityAudit(ctx, tx, record); revokeErr != nil {
					return revokeErr
				}
				replayDetected = true
				return nil
			}
			if current.session.Status != SessionStatusActive ||
				current.userStatus != UserStatusActive ||
				current.credentialStatus != CredentialStatusActive ||
				!current.session.UsableAt(params.RotatedAt) {
				return ErrSessionNotUsable
			}

			replacement, createErr := NewSession(NewSessionParams{
				ID:                params.ReplacementSessionID,
				FamilyID:          current.session.FamilyID,
				UserID:            current.session.UserID,
				AuthenticatedBy:   current.session.AuthenticatedBy,
				SecretDigest:      replacementDigest,
				CSRFSecretDigest:  replacementCSRFDigest,
				ClientIP:          params.ClientIP,
				UserAgent:         params.UserAgent,
				CreatedAt:         params.RotatedAt,
				IdleExpiresAt:     params.IdleExpiresAt,
				AbsoluteExpiresAt: current.session.AbsoluteExpiresAt,
			})
			if createErr != nil {
				return createErr
			}
			storedReplacement, createErr := insertSession(ctx, tx, replacement)
			if createErr != nil {
				return createErr
			}
			if _, createErr = supersedeSession(
				ctx,
				tx,
				current.session,
				storedReplacement.ID,
				params.RotatedAt,
			); createErr != nil {
				return createErr
			}
			record := SecurityAuditRecord{
				Operation:       SecurityOperationSessionRefresh,
				Outcome:         SecurityOutcomeSuccess,
				Reason:          SecurityReasonSessionRotated,
				UserID:          &storedReplacement.UserID,
				CredentialID:    &storedReplacement.AuthenticatedBy,
				SessionID:       &storedReplacement.ID,
				SessionFamilyID: &storedReplacement.FamilyID,
				ClientIP:        storedReplacement.ClientIP,
				UserAgent:       storedReplacement.UserAgent,
				OccurredAt:      params.RotatedAt,
			}
			if createErr = enqueueSecurityAudit(ctx, tx, record); createErr != nil {
				return createErr
			}
			result = CreatedSession{
				Family:     current.family,
				Session:    storedReplacement,
				Secret:     replacementSecret,
				CSRFSecret: replacementCSRF,
			}
			return nil
		},
	)
	if err != nil {
		result.clearSecrets()
		return CreatedSession{}, err
	}
	if replayDetected {
		return CreatedSession{}, ErrSessionReplayDetected
	}
	return result, nil
}

func (created *CreatedSession) clearSecrets() {
	if created == nil {
		return
	}
	clear(created.Secret.value[:])
	clear(created.CSRFSecret.value[:])
}

func (repository *SessionRepository) RevokeCurrent(
	ctx context.Context,
	secret SessionSecret,
	revokedAt time.Time,
	reason string,
) (Session, error) {
	if err := repository.available(); err != nil {
		return Session{}, err
	}
	if err := validateTime("revoked_at", revokedAt); err != nil {
		return Session{}, err
	}
	if err := validateReason("revocation_reason", reason); err != nil {
		return Session{}, err
	}
	digest, err := secret.Digest()
	if err != nil {
		return Session{}, err
	}

	var revoked Session
	err = repository.db.WithinTransaction(
		ctx,
		func(tx database.Transaction) error {
			current, lockErr := lockSessionByDigest(ctx, tx, digest)
			if lockErr != nil {
				return lockErr
			}
			if current.family.Status != SessionFamilyStatusActive ||
				current.session.Status != SessionStatusActive ||
				revokedAt.Before(current.session.UpdatedAt) {
				return ErrSessionNotUsable
			}
			revoked, lockErr = revokeSession(
				ctx,
				tx,
				current.session,
				revokedAt,
				reason,
			)
			if lockErr != nil {
				return lockErr
			}
			record := SecurityAuditRecord{
				Operation:       SecurityOperationSessionLogout,
				Outcome:         SecurityOutcomeSuccess,
				Reason:          SecurityReasonSessionRevoked,
				UserID:          &revoked.UserID,
				CredentialID:    &revoked.AuthenticatedBy,
				SessionID:       &revoked.ID,
				SessionFamilyID: &revoked.FamilyID,
				ClientIP:        revoked.ClientIP,
				UserAgent:       revoked.UserAgent,
				OccurredAt:      revokedAt,
			}
			return enqueueSecurityAudit(ctx, tx, record)
		},
	)
	if err != nil {
		return Session{}, err
	}
	return revoked, nil
}

func (repository *SessionRepository) RevokeFamily(
	ctx context.Context,
	familyID SessionFamilyID,
	userID UserID,
	revokedAt time.Time,
	reason string,
) error {
	if err := repository.available(); err != nil {
		return err
	}
	if err := validateSessionFamilyID(familyID); err != nil {
		return err
	}
	if err := validateUserID(userID); err != nil {
		return err
	}
	if err := validateTime("revoked_at", revokedAt); err != nil {
		return err
	}
	if err := validateReason("revocation_reason", reason); err != nil {
		return err
	}

	return repository.db.WithinTransaction(
		ctx,
		func(tx database.Transaction) error {
			family, lockErr := lockSessionFamily(ctx, tx, familyID, userID)
			if lockErr != nil {
				return lockErr
			}
			if family.Status != SessionFamilyStatusActive {
				return nil
			}
			return revokeLockedFamily(ctx, tx, family, revokedAt, reason)
		},
	)
}

func (repository *SessionRepository) RevokeAllForUser(
	ctx context.Context,
	userID UserID,
	revokedAt time.Time,
	reason string,
) (int64, error) {
	if err := repository.available(); err != nil {
		return 0, err
	}
	if err := validateUserID(userID); err != nil {
		return 0, err
	}
	if err := validateTime("revoked_at", revokedAt); err != nil {
		return 0, err
	}
	if err := validateReason("revocation_reason", reason); err != nil {
		return 0, err
	}

	var revokedSessions int64
	err := repository.db.WithinTransaction(
		ctx,
		func(tx database.Transaction) error {
			var revokeErr error
			revokedSessions, revokeErr = revokeAllSessionsForUser(
				ctx, tx, userID, revokedAt, reason,
			)
			return revokeErr
		},
	)
	if err != nil {
		return 0, err
	}
	return revokedSessions, nil
}

func (repository *SessionRepository) RevokeAllForUserInTransaction(
	ctx context.Context,
	tx database.Transaction,
	userID UserID,
	revokedAt time.Time,
	reason string,
) (int64, error) {
	if repository == nil || repository.db == nil || tx == nil {
		return 0, ErrRepositoryUnavailable
	}
	if err := validateUserID(userID); err != nil {
		return 0, err
	}
	if err := validateTime("revoked_at", revokedAt); err != nil {
		return 0, err
	}
	if err := validateReason("revocation_reason", reason); err != nil {
		return 0, err
	}
	return revokeAllSessionsForUser(ctx, tx, userID, revokedAt, reason)
}

func revokeAllSessionsForUser(
	ctx context.Context,
	tx database.Transaction,
	userID UserID,
	revokedAt time.Time,
	reason string,
) (int64, error) {
	if _, err := tx.Exec(
		ctx,
		`SELECT id
		 FROM auth.session_families
		 WHERE user_id = $1::uuid AND status = 'active'
		 ORDER BY id
		 FOR UPDATE`,
		userID,
	); err != nil {
		return 0, mapSessionWriteError("lock identity session families", err)
	}
	familyTag, err := tx.Exec(
		ctx,
		`UPDATE auth.session_families
		 SET status = 'revoked',
		     revoked_at = $2,
		     revocation_reason = $3,
		     updated_at = $2
		 WHERE user_id = $1::uuid
		   AND status = 'active'`,
		userID,
		revokedAt,
		reason,
	)
	if err != nil {
		return 0, mapSessionWriteError("revoke identity session families", err)
	}
	if familyTag.RowsAffected() == 0 {
		return 0, nil
	}
	sessionTag, err := tx.Exec(
		ctx,
		`UPDATE auth.sessions
		 SET status = 'revoked',
		     revoked_at = $2,
		     revocation_reason = $3,
		     updated_at = $2
		 WHERE user_id = $1::uuid
		   AND status = 'active'`,
		userID,
		revokedAt,
		reason,
	)
	if err != nil {
		return 0, mapSessionWriteError("revoke identity sessions", err)
	}
	return sessionTag.RowsAffected(), nil
}

func (repository *SessionRepository) available() error {
	if repository == nil || repository.db == nil || repository.secrets == nil {
		return ErrRepositoryUnavailable
	}
	return nil
}

func insertSessionFamily(
	ctx context.Context,
	tx database.Transaction,
	family SessionFamily,
) (SessionFamily, error) {
	stored, err := scanSessionFamily(tx.QueryRow(
		ctx,
		`INSERT INTO auth.session_families (
		    id, user_id, status, revocation_reason, revoked_at,
		    created_at, updated_at
		 ) VALUES ($1::uuid, $2::uuid, $3, $4, $5, $6, $7)
		 RETURNING `+sessionFamilyProjection("session_families"),
		family.ID,
		family.UserID,
		family.Status,
		nullableReason(family.RevocationReason),
		family.RevokedAt,
		family.CreatedAt,
		family.UpdatedAt,
	))
	if err != nil {
		return SessionFamily{}, mapSessionWriteError(
			"create identity session family",
			err,
		)
	}
	return stored, nil
}

func insertSession(
	ctx context.Context,
	tx database.Transaction,
	session Session,
) (Session, error) {
	secretDigest := session.SecretDigest.Bytes()
	defer clear(secretDigest)
	csrfDigest := session.CSRFSecretDigest.Bytes()
	defer clear(csrfDigest)
	stored, err := scanSession(tx.QueryRow(
		ctx,
		`INSERT INTO auth.sessions (
		    id, family_id, user_id, authenticated_by,
		    secret_digest, csrf_secret_digest, status,
		    client_ip, user_agent, last_seen_at,
		    idle_expires_at, absolute_expires_at,
		    superseded_at, superseded_by_session_id,
		    revoked_at, revocation_reason, created_at, updated_at
		 ) VALUES (
		    $1::uuid, $2::uuid, $3::uuid, $4::uuid,
		    $5, $6, $7, NULLIF($8, '')::inet, $9, $10,
		    $11, $12, $13, $14::uuid, $15, $16, $17, $18
		 )
		 RETURNING `+sessionProjection("sessions"),
		session.ID,
		session.FamilyID,
		session.UserID,
		session.AuthenticatedBy,
		secretDigest,
		csrfDigest,
		session.Status,
		session.ClientIP,
		session.UserAgent,
		session.LastSeenAt,
		session.IdleExpiresAt,
		session.AbsoluteExpiresAt,
		session.SupersededAt,
		nullableSessionID(session.SupersededBySessionID),
		session.RevokedAt,
		nullableReason(session.RevocationReason),
		session.CreatedAt,
		session.UpdatedAt,
	))
	if err != nil {
		return Session{}, mapSessionWriteError("create identity session", err)
	}
	return stored, nil
}

func lockSessionByDigest(
	ctx context.Context,
	tx database.Transaction,
	digest SecretDigest,
) (lockedSession, error) {
	digestBytes := digest.Bytes()
	defer clear(digestBytes)
	var familyID string
	var userID string
	err := tx.QueryRow(
		ctx,
		`SELECT family_id::text, user_id::text
		 FROM auth.sessions
		 WHERE secret_digest = $1`,
		digestBytes,
	).Scan(&familyID, &userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return lockedSession{}, ErrSessionNotUsable
	}
	if err != nil {
		return lockedSession{}, mapSessionReadError(
			"locate identity session family",
			err,
		)
	}

	family, err := lockSessionFamily(
		ctx,
		tx,
		SessionFamilyID(familyID),
		UserID(userID),
	)
	if err != nil {
		return lockedSession{}, err
	}
	var sessionDestinations sessionScanDestinations
	var userStatus string
	var credentialStatus string
	destinations := sessionDestinations.values()
	destinations = append(destinations, &userStatus, &credentialStatus)
	err = tx.QueryRow(
		ctx,
		`SELECT `+sessionProjection("s")+`,
		        u.status,
		        c.status
		 FROM auth.sessions AS s
		 JOIN auth.users AS u ON u.id = s.user_id
		 JOIN auth.credentials AS c
		   ON c.id = s.authenticated_by AND c.user_id = s.user_id
		 WHERE s.secret_digest = $1
		   AND s.family_id = $2::uuid
		   AND s.user_id = $3::uuid
		 FOR UPDATE OF s`,
		digestBytes,
		family.ID,
		family.UserID,
	).Scan(destinations...)
	if errors.Is(err, pgx.ErrNoRows) {
		return lockedSession{}, ErrSessionNotUsable
	}
	if err != nil {
		return lockedSession{}, mapSessionReadError(
			"lock identity session",
			err,
		)
	}
	session, err := sessionDestinations.session()
	if err != nil {
		return lockedSession{}, err
	}
	return lockedSession{
		session:          session,
		family:           family,
		userStatus:       UserStatus(userStatus),
		credentialStatus: CredentialStatus(credentialStatus),
	}, nil
}

func lockSessionFamily(
	ctx context.Context,
	tx database.Transaction,
	familyID SessionFamilyID,
	userID UserID,
) (SessionFamily, error) {
	family, err := scanSessionFamily(tx.QueryRow(
		ctx,
		`SELECT `+sessionFamilyProjection("f")+`
		 FROM auth.session_families AS f
		 WHERE f.id = $1::uuid AND f.user_id = $2::uuid
		 FOR UPDATE`,
		familyID,
		userID,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return SessionFamily{}, ErrSessionFamilyNotFound
	}
	if err != nil {
		return SessionFamily{}, mapSessionReadError(
			"lock identity session family",
			err,
		)
	}
	return family, nil
}

func supersedeSession(
	ctx context.Context,
	tx database.Transaction,
	current Session,
	replacementID SessionID,
	supersededAt time.Time,
) (Session, error) {
	stored, err := scanSession(tx.QueryRow(
		ctx,
		`UPDATE auth.sessions AS s
		 SET status = 'superseded',
		     superseded_at = $2,
		     superseded_by_session_id = $3::uuid,
		     updated_at = $2
		 WHERE s.id = $1::uuid AND s.status = 'active'
		 RETURNING `+sessionProjection("s"),
		current.ID,
		supersededAt,
		replacementID,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrConcurrentRepositoryUpdate
	}
	if err != nil {
		return Session{}, mapSessionWriteError("supersede identity session", err)
	}
	return stored, nil
}

func revokeSession(
	ctx context.Context,
	tx database.Transaction,
	current Session,
	revokedAt time.Time,
	reason string,
) (Session, error) {
	stored, err := scanSession(tx.QueryRow(
		ctx,
		`UPDATE auth.sessions AS s
		 SET status = 'revoked',
		     revoked_at = $2,
		     revocation_reason = $3,
		     updated_at = $2
		 WHERE s.id = $1::uuid AND s.status = 'active'
		 RETURNING `+sessionProjection("s"),
		current.ID,
		revokedAt,
		reason,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrConcurrentRepositoryUpdate
	}
	if err != nil {
		return Session{}, mapSessionWriteError("revoke identity session", err)
	}
	return stored, nil
}

func recordSessionActivity(
	ctx context.Context,
	tx database.Transaction,
	current Session,
	observedAt time.Time,
	idleExpiresAt time.Time,
) (Session, error) {
	stored, err := scanSession(tx.QueryRow(
		ctx,
		`UPDATE auth.sessions AS s
		 SET last_seen_at = $2,
		     idle_expires_at = $3,
		     updated_at = $2
		 WHERE s.id = $1::uuid
		   AND s.status = 'active'
		   AND s.last_seen_at = $4
		   AND s.updated_at = $5
		 RETURNING `+sessionProjection("s"),
		current.ID,
		observedAt,
		idleExpiresAt,
		current.LastSeenAt,
		current.UpdatedAt,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return Session{}, ErrConcurrentRepositoryUpdate
	}
	if err != nil {
		return Session{}, mapSessionWriteError(
			"record identity session activity",
			err,
		)
	}
	return stored, nil
}

func revokeLockedFamily(
	ctx context.Context,
	tx database.Transaction,
	family SessionFamily,
	revokedAt time.Time,
	reason string,
) error {
	if revokedAt.Before(family.UpdatedAt) {
		return invalidField("revoked_at", "must not precede the current family state")
	}
	familyTag, err := tx.Exec(
		ctx,
		`UPDATE auth.session_families
		 SET status = 'revoked',
		     revoked_at = $2,
		     revocation_reason = $3,
		     updated_at = $2
		 WHERE id = $1::uuid AND status = 'active'`,
		family.ID,
		revokedAt,
		reason,
	)
	if err != nil {
		return mapSessionWriteError("revoke identity session family", err)
	}
	if familyTag.RowsAffected() != 1 {
		return ErrConcurrentRepositoryUpdate
	}
	_, err = tx.Exec(
		ctx,
		`UPDATE auth.sessions
		 SET status = 'revoked',
		     revoked_at = $2,
		     revocation_reason = $3,
		     updated_at = $2
		 WHERE family_id = $1::uuid
		   AND status = 'active'`,
		family.ID,
		revokedAt,
		reason,
	)
	if err != nil {
		return mapSessionWriteError("revoke identity session family members", err)
	}
	return nil
}

func sessionProjection(alias string) string {
	return alias + `.id::text,
	` + alias + `.family_id::text,
	` + alias + `.user_id::text,
	` + alias + `.authenticated_by::text,
	` + alias + `.secret_digest,
	` + alias + `.csrf_secret_digest,
	` + alias + `.status,
	COALESCE(HOST(` + alias + `.client_ip), ''),
	` + alias + `.user_agent,
	` + alias + `.last_seen_at,
	` + alias + `.idle_expires_at,
	` + alias + `.absolute_expires_at,
	` + alias + `.superseded_at,
	` + alias + `.superseded_by_session_id::text,
	` + alias + `.revoked_at,
	` + alias + `.revocation_reason,
	` + alias + `.created_at,
	` + alias + `.updated_at`
}

func sessionFamilyProjection(alias string) string {
	return alias + `.id::text,
	` + alias + `.user_id::text,
	` + alias + `.status,
	` + alias + `.revocation_reason,
	` + alias + `.revoked_at,
	` + alias + `.created_at,
	` + alias + `.updated_at`
}

func scanSession(row pgx.Row) (Session, error) {
	var (
		id                    string
		familyID              string
		userID                string
		authenticatedBy       string
		secretDigest          []byte
		csrfSecretDigest      []byte
		status                string
		supersededBySessionID *string
		revocationReason      *string
		session               Session
	)
	if err := row.Scan(
		&id,
		&familyID,
		&userID,
		&authenticatedBy,
		&secretDigest,
		&csrfSecretDigest,
		&status,
		&session.ClientIP,
		&session.UserAgent,
		&session.LastSeenAt,
		&session.IdleExpiresAt,
		&session.AbsoluteExpiresAt,
		&session.SupersededAt,
		&supersededBySessionID,
		&session.RevokedAt,
		&revocationReason,
		&session.CreatedAt,
		&session.UpdatedAt,
	); err != nil {
		return Session{}, err
	}
	defer clear(secretDigest)
	defer clear(csrfSecretDigest)
	digest, err := NewSecretDigest(secretDigest)
	if err != nil {
		return Session{}, fmt.Errorf("decode identity session: %w", err)
	}
	csrfDigest, err := NewSecretDigest(csrfSecretDigest)
	if err != nil {
		return Session{}, fmt.Errorf("decode identity session: %w", err)
	}
	session.ID = SessionID(id)
	session.FamilyID = SessionFamilyID(familyID)
	session.UserID = UserID(userID)
	session.AuthenticatedBy = CredentialID(authenticatedBy)
	session.SecretDigest = digest
	session.CSRFSecretDigest = csrfDigest
	session.Status = SessionStatus(status)
	if supersededBySessionID != nil {
		value := SessionID(*supersededBySessionID)
		session.SupersededBySessionID = &value
	}
	if revocationReason != nil {
		session.RevocationReason = *revocationReason
	}
	if err := session.Validate(); err != nil {
		return Session{}, fmt.Errorf("decode identity session: %w", err)
	}
	return session, nil
}

func scanSessionFamily(row pgx.Row) (SessionFamily, error) {
	var (
		id               string
		userID           string
		status           string
		revocationReason *string
		family           SessionFamily
	)
	if err := row.Scan(
		&id,
		&userID,
		&status,
		&revocationReason,
		&family.RevokedAt,
		&family.CreatedAt,
		&family.UpdatedAt,
	); err != nil {
		return SessionFamily{}, err
	}
	family.ID = SessionFamilyID(id)
	family.UserID = UserID(userID)
	family.Status = SessionFamilyStatus(status)
	if revocationReason != nil {
		family.RevocationReason = *revocationReason
	}
	if err := family.Validate(); err != nil {
		return SessionFamily{}, fmt.Errorf("decode identity session family: %w", err)
	}
	return family, nil
}

type sessionScanDestinations struct {
	id                    string
	familyID              string
	userID                string
	authenticatedBy       string
	secretDigest          []byte
	csrfSecretDigest      []byte
	status                string
	clientIP              string
	userAgent             string
	lastSeenAt            time.Time
	idleExpiresAt         time.Time
	absoluteExpiresAt     time.Time
	supersededAt          *time.Time
	supersededBySessionID *string
	revokedAt             *time.Time
	revocationReason      *string
	createdAt             time.Time
	updatedAt             time.Time
}

func (destinations *sessionScanDestinations) values() []any {
	return []any{
		&destinations.id,
		&destinations.familyID,
		&destinations.userID,
		&destinations.authenticatedBy,
		&destinations.secretDigest,
		&destinations.csrfSecretDigest,
		&destinations.status,
		&destinations.clientIP,
		&destinations.userAgent,
		&destinations.lastSeenAt,
		&destinations.idleExpiresAt,
		&destinations.absoluteExpiresAt,
		&destinations.supersededAt,
		&destinations.supersededBySessionID,
		&destinations.revokedAt,
		&destinations.revocationReason,
		&destinations.createdAt,
		&destinations.updatedAt,
	}
}

func (destinations *sessionScanDestinations) session() (Session, error) {
	defer clear(destinations.secretDigest)
	defer clear(destinations.csrfSecretDigest)
	digest, err := NewSecretDigest(destinations.secretDigest)
	if err != nil {
		return Session{}, fmt.Errorf("decode identity session: %w", err)
	}
	csrfDigest, err := NewSecretDigest(destinations.csrfSecretDigest)
	if err != nil {
		return Session{}, fmt.Errorf("decode identity session: %w", err)
	}
	session := Session{
		ID:                SessionID(destinations.id),
		FamilyID:          SessionFamilyID(destinations.familyID),
		UserID:            UserID(destinations.userID),
		AuthenticatedBy:   CredentialID(destinations.authenticatedBy),
		SecretDigest:      digest,
		CSRFSecretDigest:  csrfDigest,
		Status:            SessionStatus(destinations.status),
		ClientIP:          destinations.clientIP,
		UserAgent:         destinations.userAgent,
		LastSeenAt:        destinations.lastSeenAt,
		IdleExpiresAt:     destinations.idleExpiresAt,
		AbsoluteExpiresAt: destinations.absoluteExpiresAt,
		SupersededAt:      destinations.supersededAt,
		RevokedAt:         destinations.revokedAt,
		CreatedAt:         destinations.createdAt,
		UpdatedAt:         destinations.updatedAt,
	}
	if destinations.supersededBySessionID != nil {
		value := SessionID(*destinations.supersededBySessionID)
		session.SupersededBySessionID = &value
	}
	if destinations.revocationReason != nil {
		session.RevocationReason = *destinations.revocationReason
	}
	if err := session.Validate(); err != nil {
		return Session{}, fmt.Errorf("decode identity session: %w", err)
	}
	return session, nil
}

func nullableReason(reason string) any {
	if reason == "" {
		return nil
	}
	return reason
}

func nullableSessionID(id *SessionID) any {
	if id == nil {
		return nil
	}
	return *id
}
