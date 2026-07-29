package identity

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/jackc/pgx/v5"
)

// AuthenticationStore is the persistence boundary used by authentication
// use cases. Keeping it narrower than the repositories makes the application
// logic independently testable and preserves the transaction boundary around
// credential upgrades and session creation.
type AuthenticationStore interface {
	FindLoginIdentity(
		ctx context.Context,
		normalizedEmail string,
	) (User, Credential, error)
	CommitLogin(ctx context.Context, commit LoginCommit) (CreatedSession, error)
	VerifySession(
		ctx context.Context,
		secret SessionSecret,
		at time.Time,
		minimumActivityUpdateInterval time.Duration,
	) (Session, error)
	VerifyBrowserMutation(
		ctx context.Context,
		secret SessionSecret,
		csrfSecret CSRFSecret,
		at time.Time,
		minimumActivityUpdateInterval time.Duration,
	) (Session, error)
	RotateSession(
		ctx context.Context,
		params RotateSessionParams,
	) (CreatedSession, error)
	RevokeSession(
		ctx context.Context,
		secret SessionSecret,
		revokedAt time.Time,
		reason string,
	) error
	FindUserByID(ctx context.Context, id UserID) (User, error)
	FindActivePasswordCredential(
		ctx context.Context,
		userID UserID,
	) (Credential, error)
	CommitFirstLoginPasswordChange(
		ctx context.Context,
		credential Credential,
		expectedUpdatedAt time.Time,
		changedAt time.Time,
	) (Credential, int64, error)
}

// LoginCommit contains the state that must be persisted atomically after a
// password has been verified. ExpectedCredentialUpdatedAt protects a login
// from racing a password or credential-status change.
type LoginCommit struct {
	Credential                  Credential
	ExpectedCredentialUpdatedAt time.Time
	Session                     CreateSessionParams
	PasswordHashUpgraded        bool
}

type loginFailureAuditStore interface {
	RecordLoginFailure(
		ctx context.Context,
		userID *UserID,
		clientIP string,
		userAgent string,
		occurredAt time.Time,
	) error
}

// PostgreSQLAuthenticationStore composes the identity repositories into the
// atomic operations required by the authentication application layer.
type PostgreSQLAuthenticationStore struct {
	db       SessionDatabase
	users    *UserRepository
	sessions *SessionRepository
}

func NewPostgreSQLAuthenticationStore(
	db SessionDatabase,
) *PostgreSQLAuthenticationStore {
	return &PostgreSQLAuthenticationStore{
		db:       db,
		users:    NewUserRepository(db),
		sessions: NewSessionRepository(db),
	}
}

func (store *PostgreSQLAuthenticationStore) available() error {
	if store == nil || store.db == nil || store.users == nil || store.sessions == nil {
		return ErrRepositoryUnavailable
	}
	return nil
}

func (store *PostgreSQLAuthenticationStore) FindLoginIdentity(
	ctx context.Context,
	normalizedEmail string,
) (User, Credential, error) {
	if err := store.available(); err != nil {
		return User{}, Credential{}, err
	}
	user, credential, err := scanLoginIdentity(store.db.QueryRow(
		ctx,
		`SELECT
		    u.id::text,
		    u.email,
		    u.normalized_email,
		    u.status,
		    u.status_changed_at,
		    u.email_verified_at,
		    u.created_at,
		    u.updated_at,
		    c.id::text,
		    c.user_id::text,
		    c.kind,
		    c.password_algorithm,
		    c.password_hash,
		    c.status,
		    c.must_change_at_next_login,
		    c.last_verified_at,
		    c.revoked_at,
		    c.created_at,
		    c.updated_at
		 FROM auth.users AS u
		 JOIN auth.credentials AS c
		   ON c.user_id = u.id
		  AND c.kind = 'password'
		  AND c.status = 'active'
		 WHERE u.normalized_email = $1`,
		normalizedEmail,
	))
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, Credential{}, ErrUserNotFound
	}
	if err != nil {
		return User{}, Credential{}, mapSessionReadError(
			"find identity login subject",
			err,
		)
	}
	return user, credential, nil
}

func scanLoginIdentity(row pgx.Row) (User, Credential, error) {
	var (
		userID              string
		userStatus          string
		credentialID        string
		credentialUserID    string
		credentialKind      string
		passwordAlgorithm   string
		encodedPasswordHash string
		credentialStatus    string
		user                User
		credential          Credential
	)
	if err := row.Scan(
		&userID,
		&user.Email,
		&user.NormalizedEmail,
		&userStatus,
		&user.StatusChangedAt,
		&user.EmailVerifiedAt,
		&user.CreatedAt,
		&user.UpdatedAt,
		&credentialID,
		&credentialUserID,
		&credentialKind,
		&passwordAlgorithm,
		&encodedPasswordHash,
		&credentialStatus,
		&credential.MustChangeAtNextLogin,
		&credential.LastVerifiedAt,
		&credential.RevokedAt,
		&credential.CreatedAt,
		&credential.UpdatedAt,
	); err != nil {
		return User{}, Credential{}, err
	}
	user.ID = UserID(userID)
	user.Status = UserStatus(userStatus)
	if err := user.Validate(); err != nil {
		return User{}, Credential{}, fmt.Errorf("decode login user: %w", err)
	}
	passwordHash, err := NewPasswordHash(encodedPasswordHash)
	if err != nil {
		return User{}, Credential{}, fmt.Errorf("decode login credential: %w", err)
	}
	credential.ID = CredentialID(credentialID)
	credential.UserID = UserID(credentialUserID)
	credential.Kind = CredentialKind(credentialKind)
	credential.PasswordAlgorithm = PasswordAlgorithm(passwordAlgorithm)
	credential.PasswordHash = passwordHash
	credential.Status = CredentialStatus(credentialStatus)
	if err := credential.Validate(); err != nil {
		return User{}, Credential{}, fmt.Errorf("decode login credential: %w", err)
	}
	return user, credential, nil
}

func (store *PostgreSQLAuthenticationStore) CommitLogin(
	ctx context.Context,
	commit LoginCommit,
) (CreatedSession, error) {
	if err := store.available(); err != nil {
		return CreatedSession{}, err
	}
	var created CreatedSession
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		credentials := NewCredentialRepository(tx)
		if _, updateErr := credentials.Update(
			ctx,
			commit.Credential,
			commit.ExpectedCredentialUpdatedAt,
		); updateErr != nil {
			return fmt.Errorf("commit authenticated credential: %w", updateErr)
		}
		var createErr error
		created, createErr = store.sessions.CreateInTransaction(
			ctx,
			tx,
			commit.Session,
		)
		if createErr != nil {
			return fmt.Errorf("commit authenticated session: %w", createErr)
		}
		record := SecurityAuditRecord{
			Operation:       SecurityOperationLogin,
			Outcome:         SecurityOutcomeSuccess,
			Reason:          SecurityReasonAuthenticated,
			UserID:          &created.Session.UserID,
			CredentialID:    &created.Session.AuthenticatedBy,
			SessionID:       &created.Session.ID,
			SessionFamilyID: &created.Session.FamilyID,
			ClientIP:        created.Session.ClientIP,
			UserAgent:       created.Session.UserAgent,
			HashUpgraded:    commit.PasswordHashUpgraded,
			OccurredAt:      created.Session.CreatedAt,
		}
		return enqueueSecurityAudit(ctx, tx, record)
	})
	if err != nil {
		created.clearSecrets()
		return CreatedSession{}, err
	}
	return created, nil
}

func (store *PostgreSQLAuthenticationStore) RecordLoginFailure(
	ctx context.Context,
	userID *UserID,
	clientIP string,
	userAgent string,
	occurredAt time.Time,
) error {
	if err := store.available(); err != nil {
		return err
	}
	record := SecurityAuditRecord{
		Operation:  SecurityOperationLogin,
		Outcome:    SecurityOutcomeFailure,
		Reason:     SecurityReasonInvalidCredentials,
		UserID:     userID,
		ClientIP:   clientIP,
		UserAgent:  userAgent,
		OccurredAt: occurredAt,
	}
	return store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		return enqueueSecurityAudit(ctx, tx, record)
	})
}

func (store *PostgreSQLAuthenticationStore) VerifySession(
	ctx context.Context,
	secret SessionSecret,
	at time.Time,
	minimumActivityUpdateInterval time.Duration,
) (Session, error) {
	if err := store.available(); err != nil {
		return Session{}, err
	}
	return store.sessions.VerifyAndRecordActivity(
		ctx,
		secret,
		at,
		minimumActivityUpdateInterval,
	)
}

func (store *PostgreSQLAuthenticationStore) VerifyBrowserMutation(
	ctx context.Context,
	secret SessionSecret,
	csrfSecret CSRFSecret,
	at time.Time,
	minimumActivityUpdateInterval time.Duration,
) (Session, error) {
	if err := store.available(); err != nil {
		return Session{}, err
	}
	return store.sessions.VerifyBrowserMutationAndRecordActivity(
		ctx,
		secret,
		csrfSecret,
		at,
		minimumActivityUpdateInterval,
	)
}

func (store *PostgreSQLAuthenticationStore) RotateSession(
	ctx context.Context,
	params RotateSessionParams,
) (CreatedSession, error) {
	if err := store.available(); err != nil {
		return CreatedSession{}, err
	}
	return store.sessions.Rotate(ctx, params)
}

func (store *PostgreSQLAuthenticationStore) RevokeSession(
	ctx context.Context,
	secret SessionSecret,
	revokedAt time.Time,
	reason string,
) error {
	if err := store.available(); err != nil {
		return err
	}
	_, err := store.sessions.RevokeCurrent(ctx, secret, revokedAt, reason)
	return err
}

func (store *PostgreSQLAuthenticationStore) FindUserByID(
	ctx context.Context,
	id UserID,
) (User, error) {
	if err := store.available(); err != nil {
		return User{}, err
	}
	return store.users.FindByID(ctx, id)
}

func (store *PostgreSQLAuthenticationStore) FindActivePasswordCredential(
	ctx context.Context,
	userID UserID,
) (Credential, error) {
	if err := store.available(); err != nil {
		return Credential{}, err
	}
	return NewCredentialRepository(store.db).FindActivePasswordByUserID(ctx, userID)
}

func (store *PostgreSQLAuthenticationStore) CommitFirstLoginPasswordChange(
	ctx context.Context,
	credential Credential,
	expectedUpdatedAt time.Time,
	changedAt time.Time,
) (Credential, int64, error) {
	if err := store.available(); err != nil {
		return Credential{}, 0, err
	}
	if credential.MustChangeAtNextLogin {
		return Credential{}, 0, invalidField(
			"must_change_at_next_login",
			"must be cleared",
		)
	}
	var updated Credential
	var revoked int64
	err := store.db.WithinTransaction(ctx, func(tx database.Transaction) error {
		var updateErr error
		updated, updateErr = NewCredentialRepository(tx).Update(
			ctx, credential, expectedUpdatedAt,
		)
		if updateErr != nil {
			return updateErr
		}
		revoked, updateErr = store.sessions.RevokeAllForUserInTransaction(
			ctx,
			tx,
			credential.UserID,
			changedAt,
			SessionRevocationReasonPasswordChanged,
		)
		if updateErr != nil {
			return updateErr
		}
		record := SecurityAuditRecord{
			Operation:       SecurityOperationFirstLoginPasswordChange,
			Outcome:         SecurityOutcomeSuccess,
			Reason:          SecurityReasonPasswordChanged,
			UserID:          &updated.UserID,
			CredentialID:    &updated.ID,
			RevokedSessions: revoked,
			OccurredAt:      changedAt,
		}
		if updateErr = enqueueSecurityAudit(ctx, tx, record); updateErr != nil {
			return updateErr
		}
		return enqueueIdentityEvent(
			ctx,
			tx,
			passwordChangedEventType,
			string(updated.UserID),
			changedAt,
			passwordChangedPayload{
				UserID: updated.UserID, CredentialID: updated.ID,
				Reason: SecurityReasonPasswordChanged, RevokedSessions: revoked,
			},
		)
	})
	if err != nil {
		return Credential{}, 0, err
	}
	return updated, revoked, nil
}
