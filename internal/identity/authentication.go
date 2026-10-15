package identity

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

const sessionRevocationReasonLogout = "logout"

const maximumConcurrentPasswordVerifications = 64

var (
	// ErrInvalidCredentials is deliberately shared by every public login
	// rejection so callers cannot distinguish an unknown, disabled, or
	// incorrectly authenticated account.
	ErrInvalidCredentials = errors.New("invalid email or password")
	ErrInvalidSession     = errors.New("identity session is invalid")
	ErrInvalidCSRF        = errors.New("identity CSRF token is invalid")
	ErrAuthenticationBusy = errors.New(
		"identity password verification capacity is unavailable",
	)
	ErrAuthenticationConflict = errors.New(
		"identity authentication state changed; retry the operation",
	)
	ErrAuthenticationUnavailable = errors.New(
		"identity authentication service is unavailable",
	)
	ErrIdentityIDGenerationFailed = errors.New(
		"identity identifier generation failed",
	)
	ErrInvalidCurrentPassword    = errors.New("invalid current password")
	ErrPasswordChangeNotRequired = errors.New(
		"first-login password change is not required",
	)
	ErrPasswordReuse = errors.New("new password must differ from the current password")
)

type AuthenticationConfig struct {
	IdleTimeout                        time.Duration
	AbsoluteTimeout                    time.Duration
	MinimumActivityUpdateInterval      time.Duration
	MaxConcurrentPasswordVerifications int
}

func DefaultAuthenticationConfig() AuthenticationConfig {
	return AuthenticationConfig{
		IdleTimeout:                        30 * time.Minute,
		AbsoluteTimeout:                    12 * time.Hour,
		MinimumActivityUpdateInterval:      5 * time.Minute,
		MaxConcurrentPasswordVerifications: 4,
	}
}

func (config AuthenticationConfig) Validate() error {
	switch {
	case config.IdleTimeout <= 0:
		return invalidField("idle_timeout", "must be greater than zero")
	case config.AbsoluteTimeout <= 0:
		return invalidField("absolute_timeout", "must be greater than zero")
	case config.IdleTimeout > config.AbsoluteTimeout:
		return invalidField("idle_timeout", "must not exceed absolute_timeout")
	case config.MinimumActivityUpdateInterval < 0:
		return invalidField(
			"minimum_activity_update_interval",
			"must not be negative",
		)
	case config.MaxConcurrentPasswordVerifications < 1:
		return invalidField(
			"max_concurrent_password_verifications",
			"must be greater than zero",
		)
	case config.MaxConcurrentPasswordVerifications > maximumConcurrentPasswordVerifications:
		return invalidField(
			"max_concurrent_password_verifications",
			"exceeds the process-safety maximum",
		)
	default:
		return nil
	}
}

type PasswordEngine interface {
	Hash(password []byte) (PasswordHash, error)
	Verify(
		password []byte,
		algorithm PasswordAlgorithm,
		hash PasswordHash,
	) (PasswordVerification, error)
}

type IdentityIDGenerator interface {
	NewID() (string, error)
}

type AuthenticationClock interface {
	Now() time.Time
}

type randomIdentityIDGenerator struct{}

func (randomIdentityIDGenerator) NewID() (string, error) {
	id, err := uuid.NewRandom()
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrIdentityIDGenerationFailed, err)
	}
	return id.String(), nil
}

type utcAuthenticationClock struct{}

func (utcAuthenticationClock) Now() time.Time {
	return time.Now().UTC()
}

type AuthenticationService struct {
	store          AuthenticationStore
	passwords      PasswordEngine
	ids            IdentityIDGenerator
	clock          AuthenticationClock
	config         AuthenticationConfig
	dummyHash      PasswordHash
	passwordPolicy PasswordPolicy
	passwordSlots  chan struct{}
}

// NewAuthenticationService constructs the application use cases. The dummy
// hash is generated once so unknown-account attempts still perform a bounded
// Argon2id verification instead of returning through a timing shortcut.
func NewAuthenticationService(
	store AuthenticationStore,
	passwords PasswordEngine,
	ids IdentityIDGenerator,
	clock AuthenticationClock,
	config AuthenticationConfig,
) (*AuthenticationService, error) {
	if store == nil || passwords == nil || ids == nil || clock == nil {
		return nil, ErrAuthenticationUnavailable
	}
	if err := config.Validate(); err != nil {
		return nil, err
	}
	dummyHash, err := passwords.Hash([]byte("kybern-login-timing-equalization-value"))
	if err != nil {
		return nil, fmt.Errorf(
			"%w: initialize login verifier: %w",
			ErrAuthenticationUnavailable,
			err,
		)
	}
	return &AuthenticationService{
		store:          store,
		passwords:      passwords,
		ids:            ids,
		clock:          clock,
		config:         config,
		dummyHash:      dummyHash,
		passwordPolicy: NewPasswordPolicy(),
		passwordSlots:  make(chan struct{}, config.MaxConcurrentPasswordVerifications),
	}, nil
}

type FirstLoginPasswordChangeInput struct {
	UserID          UserID
	CurrentPassword []byte
	NewPassword     []byte
}

type FirstLoginPasswordChangeResult struct {
	Credential      Credential
	RevokedSessions int64
}

func (service *AuthenticationService) ChangeFirstLoginPassword(
	ctx context.Context,
	input FirstLoginPasswordChangeInput,
) (FirstLoginPasswordChangeResult, error) {
	if err := service.available(); err != nil {
		return FirstLoginPasswordChangeResult{}, err
	}
	if err := validateUserID(input.UserID); err != nil {
		return FirstLoginPasswordChangeResult{}, err
	}
	if err := service.passwordPolicy.Validate(input.NewPassword); err != nil {
		return FirstLoginPasswordChangeResult{}, err
	}
	if bytes.Equal(input.CurrentPassword, input.NewPassword) {
		return FirstLoginPasswordChangeResult{}, ErrPasswordReuse
	}
	credential, err := service.store.FindActivePasswordCredential(ctx, input.UserID)
	if err != nil {
		return FirstLoginPasswordChangeResult{}, fmt.Errorf(
			"%w: find first-login credential: %w",
			ErrAuthenticationUnavailable,
			err,
		)
	}
	if !credential.MustChangeAtNextLogin {
		return FirstLoginPasswordChangeResult{}, ErrPasswordChangeNotRequired
	}
	if err := service.acquirePasswordSlot(ctx); err != nil {
		return FirstLoginPasswordChangeResult{}, err
	}
	verification, err := service.passwords.Verify(
		input.CurrentPassword,
		credential.PasswordAlgorithm,
		credential.PasswordHash,
	)
	if err != nil {
		service.releasePasswordSlot()
		return FirstLoginPasswordChangeResult{}, fmt.Errorf(
			"%w: verify current password: %w",
			ErrAuthenticationUnavailable,
			err,
		)
	}
	if !verification.Verified {
		service.releasePasswordSlot()
		return FirstLoginPasswordChangeResult{}, ErrInvalidCurrentPassword
	}
	replacement, err := service.passwords.Hash(input.NewPassword)
	service.releasePasswordSlot()
	if err != nil {
		return FirstLoginPasswordChangeResult{}, fmt.Errorf(
			"%w: hash first-login password: %w",
			ErrAuthenticationUnavailable,
			err,
		)
	}
	now := service.clock.Now().UTC()
	if !now.After(credential.UpdatedAt) {
		return FirstLoginPasswordChangeResult{}, fmt.Errorf(
			"%w: authentication clock did not advance",
			ErrAuthenticationUnavailable,
		)
	}
	expectedUpdatedAt := credential.UpdatedAt
	credential.PasswordAlgorithm = PasswordAlgorithmArgon2id
	credential.PasswordHash = replacement
	credential.MustChangeAtNextLogin = false
	credential.LastVerifiedAt = &now
	credential.UpdatedAt = now
	updated, revoked, err := service.store.CommitFirstLoginPasswordChange(
		ctx, credential, expectedUpdatedAt, now,
	)
	if err != nil {
		if errors.Is(err, ErrConcurrentRepositoryUpdate) {
			return FirstLoginPasswordChangeResult{}, ErrAuthenticationConflict
		}
		return FirstLoginPasswordChangeResult{}, fmt.Errorf(
			"%w: commit first-login password: %w",
			ErrAuthenticationUnavailable,
			err,
		)
	}
	return FirstLoginPasswordChangeResult{
		Credential: updated, RevokedSessions: revoked,
	}, nil
}

func NewPostgreSQLAuthenticationService(
	db SessionDatabase,
	config AuthenticationConfig,
) (*AuthenticationService, error) {
	if db == nil {
		return nil, ErrAuthenticationUnavailable
	}
	return NewAuthenticationService(
		NewPostgreSQLAuthenticationStore(db),
		NewPasswordHasher(),
		randomIdentityIDGenerator{},
		utcAuthenticationClock{},
		config,
	)
}

type LoginInput struct {
	Email     string
	Password  []byte
	ClientIP  string
	UserAgent string
}

type LoginResult struct {
	User                 User
	Session              CreatedSession
	MustChangePassword   bool
	PasswordHashUpgraded bool
}

func (service *AuthenticationService) Login(
	ctx context.Context,
	input LoginInput,
) (LoginResult, error) {
	if err := service.available(); err != nil {
		return LoginResult{}, err
	}

	normalizedEmail, normalizeErr := NormalizeEmail(input.Email)
	var user User
	var credential Credential
	found := normalizeErr == nil
	if found {
		var err error
		user, credential, err = service.store.FindLoginIdentity(ctx, normalizedEmail)
		switch {
		case err == nil:
		case errors.Is(err, ErrUserNotFound), errors.Is(err, ErrCredentialNotFound):
			found = false
		default:
			return LoginResult{}, fmt.Errorf(
				"%w: load login identity: %w",
				ErrAuthenticationUnavailable,
				err,
			)
		}
	}

	if err := service.acquirePasswordSlot(ctx); err != nil {
		return LoginResult{}, err
	}

	algorithm := PasswordAlgorithmArgon2id
	hash := service.dummyHash
	if found {
		algorithm = credential.PasswordAlgorithm
		hash = credential.PasswordHash
	}
	verification, err := service.passwords.Verify(input.Password, algorithm, hash)
	if err != nil {
		service.releasePasswordSlot()
		return LoginResult{}, fmt.Errorf(
			"%w: verify login password: %w",
			ErrAuthenticationUnavailable,
			err,
		)
	}
	if !found || !verification.Verified || !user.CanAuthenticate() ||
		!credential.IsActive() {
		service.releasePasswordSlot()
		if recorder, ok := service.store.(loginFailureAuditStore); ok {
			var userID *UserID
			if found {
				userID = &user.ID
			}
			if auditErr := recorder.RecordLoginFailure(
				ctx,
				userID,
				input.ClientIP,
				input.UserAgent,
				service.clock.Now().UTC(),
			); auditErr != nil {
				return LoginResult{}, fmt.Errorf(
					"%w: record rejected login: %w",
					ErrAuthenticationUnavailable,
					auditErr,
				)
			}
		}
		return LoginResult{}, ErrInvalidCredentials
	}
	var replacement PasswordHash
	if verification.NeedsRehash {
		replacement, err = service.passwords.Hash(input.Password)
		if err != nil {
			service.releasePasswordSlot()
			return LoginResult{}, fmt.Errorf(
				"%w: upgrade login password hash: %w",
				ErrAuthenticationUnavailable,
				err,
			)
		}
	}
	service.releasePasswordSlot()

	now := service.clock.Now().UTC()
	if !now.After(credential.UpdatedAt) {
		return LoginResult{}, fmt.Errorf(
			"%w: authentication clock did not advance",
			ErrAuthenticationUnavailable,
		)
	}
	expectedUpdatedAt := credential.UpdatedAt
	credential.LastVerifiedAt = &now
	credential.UpdatedAt = now
	if verification.NeedsRehash {
		credential.PasswordAlgorithm = PasswordAlgorithmArgon2id
		credential.PasswordHash = replacement
	}

	familyID, err := service.newID("session family")
	if err != nil {
		return LoginResult{}, err
	}
	sessionID, err := service.newID("session")
	if err != nil {
		return LoginResult{}, err
	}
	created, err := service.store.CommitLogin(ctx, LoginCommit{
		Credential:                  credential,
		ExpectedCredentialUpdatedAt: expectedUpdatedAt,
		PasswordHashUpgraded:        verification.NeedsRehash,
		Session: CreateSessionParams{
			FamilyID:          SessionFamilyID(familyID),
			SessionID:         SessionID(sessionID),
			UserID:            user.ID,
			AuthenticatedBy:   credential.ID,
			ClientIP:          input.ClientIP,
			UserAgent:         input.UserAgent,
			CreatedAt:         now,
			IdleExpiresAt:     now.Add(service.config.IdleTimeout),
			AbsoluteExpiresAt: now.Add(service.config.AbsoluteTimeout),
		},
	})
	if err != nil {
		switch {
		case errors.Is(err, ErrConcurrentRepositoryUpdate):
			return LoginResult{}, ErrAuthenticationConflict
		case errors.Is(err, ErrSessionSubjectNotActive):
			return LoginResult{}, ErrInvalidCredentials
		default:
			return LoginResult{}, fmt.Errorf(
				"%w: commit login: %w",
				ErrAuthenticationUnavailable,
				err,
			)
		}
	}
	return LoginResult{
		User:                 user,
		Session:              created,
		MustChangePassword:   credential.MustChangeAtNextLogin,
		PasswordHashUpgraded: verification.NeedsRehash,
	}, nil
}

type RefreshInput struct {
	SessionSecret string
	ClientIP      string
	UserAgent     string
}

func (service *AuthenticationService) Refresh(
	ctx context.Context,
	input RefreshInput,
) (CreatedSession, error) {
	if err := service.available(); err != nil {
		return CreatedSession{}, err
	}
	secret, err := NewSessionSecret(input.SessionSecret)
	if err != nil {
		return CreatedSession{}, ErrInvalidSession
	}
	replacementID, err := service.newID("replacement session")
	if err != nil {
		return CreatedSession{}, err
	}
	now := service.clock.Now().UTC()
	created, err := service.store.RotateSession(ctx, RotateSessionParams{
		CurrentSecret:        secret,
		ReplacementSessionID: SessionID(replacementID),
		RotatedAt:            now,
		IdleExpiresAt:        now.Add(service.config.IdleTimeout),
		ClientIP:             input.ClientIP,
		UserAgent:            input.UserAgent,
	})
	if err != nil {
		switch {
		case errors.Is(err, ErrSessionReplayDetected):
			return CreatedSession{}, ErrSessionReplayDetected
		case errors.Is(err, ErrSessionNotUsable), errors.Is(err, ErrSessionNotFound):
			return CreatedSession{}, ErrInvalidSession
		default:
			return CreatedSession{}, fmt.Errorf(
				"%w: rotate session: %w",
				ErrAuthenticationUnavailable,
				err,
			)
		}
	}
	return created, nil
}

func (service *AuthenticationService) Logout(
	ctx context.Context,
	rawSessionSecret string,
) error {
	if err := service.available(); err != nil {
		return err
	}
	secret, err := NewSessionSecret(rawSessionSecret)
	if err != nil {
		return nil
	}
	err = service.store.RevokeSession(
		ctx,
		secret,
		service.clock.Now().UTC(),
		sessionRevocationReasonLogout,
	)
	if errors.Is(err, ErrSessionNotUsable) || errors.Is(err, ErrSessionNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf(
			"%w: revoke session: %w",
			ErrAuthenticationUnavailable,
			err,
		)
	}
	return nil
}

type AuthenticatedPrincipal struct {
	UserID             UserID
	SessionID          SessionID
	MustChangePassword bool
}

func (service *AuthenticationService) VerifySession(
	ctx context.Context,
	rawSessionSecret string,
) (AuthenticatedPrincipal, error) {
	if err := service.available(); err != nil {
		return AuthenticatedPrincipal{}, err
	}
	session, err := service.verifySession(ctx, rawSessionSecret)
	if err != nil {
		return AuthenticatedPrincipal{}, err
	}
	required, err := service.passwordChangeRequired(ctx, session.UserID)
	if err != nil {
		return AuthenticatedPrincipal{}, err
	}
	return AuthenticatedPrincipal{
		UserID: session.UserID, SessionID: session.ID, MustChangePassword: required,
	}, nil
}

// VerifyBrowserMutation verifies the durable session and either its login
// synchronizer token or its domain-separated recovery token. Durable digests
// remain owned by Identity and are never exposed through API responses.
func (service *AuthenticationService) VerifyBrowserMutation(
	ctx context.Context,
	rawSessionSecret string,
	rawCSRFSecret string,
) (AuthenticatedPrincipal, error) {
	if err := service.available(); err != nil {
		return AuthenticatedPrincipal{}, err
	}
	csrfSecret, err := NewCSRFSecret(rawCSRFSecret)
	if err != nil {
		return AuthenticatedPrincipal{}, ErrInvalidCSRF
	}
	sessionSecret, err := NewSessionSecret(rawSessionSecret)
	if err != nil {
		return AuthenticatedPrincipal{}, ErrInvalidSession
	}
	var session Session
	if matchesRecoveryCSRF(sessionSecret, csrfSecret) {
		session, err = service.store.VerifySession(ctx, sessionSecret, service.clock.Now().UTC(), service.config.MinimumActivityUpdateInterval)
	} else {
		session, err = service.store.VerifyBrowserMutation(ctx, sessionSecret, csrfSecret, service.clock.Now().UTC(), service.config.MinimumActivityUpdateInterval)
	}
	if errors.Is(err, ErrInvalidCSRF) {
		return AuthenticatedPrincipal{}, ErrInvalidCSRF
	}
	if errors.Is(err, ErrSessionNotUsable) || errors.Is(err, ErrSessionNotFound) {
		return AuthenticatedPrincipal{}, ErrInvalidSession
	}
	if err != nil {
		return AuthenticatedPrincipal{}, fmt.Errorf(
			"%w: verify browser session: %w",
			ErrAuthenticationUnavailable,
			err,
		)
	}
	required, err := service.passwordChangeRequired(ctx, session.UserID)
	if err != nil {
		return AuthenticatedPrincipal{}, err
	}
	return AuthenticatedPrincipal{
		UserID: session.UserID, SessionID: session.ID, MustChangePassword: required,
	}, nil
}

type CurrentUserResult struct {
	User               User
	SessionID          SessionID
	MustChangePassword bool
}

func (service *AuthenticationService) CurrentUser(
	ctx context.Context,
	rawSessionSecret string,
) (CurrentUserResult, error) {
	if err := service.available(); err != nil {
		return CurrentUserResult{}, err
	}
	session, err := service.verifySession(ctx, rawSessionSecret)
	if err != nil {
		return CurrentUserResult{}, err
	}
	user, err := service.store.FindUserByID(ctx, session.UserID)
	if errors.Is(err, ErrUserNotFound) {
		return CurrentUserResult{}, ErrInvalidSession
	}
	if err != nil {
		return CurrentUserResult{}, fmt.Errorf(
			"%w: load current user: %w",
			ErrAuthenticationUnavailable,
			err,
		)
	}
	if !user.CanAuthenticate() {
		return CurrentUserResult{}, ErrInvalidSession
	}
	required, err := service.passwordChangeRequired(ctx, session.UserID)
	if err != nil {
		return CurrentUserResult{}, err
	}
	return CurrentUserResult{User: user, SessionID: session.ID, MustChangePassword: required}, nil
}

func (service *AuthenticationService) verifySession(
	ctx context.Context,
	rawSessionSecret string,
) (Session, error) {
	secret, err := NewSessionSecret(rawSessionSecret)
	if err != nil {
		return Session{}, ErrInvalidSession
	}
	session, err := service.store.VerifySession(
		ctx,
		secret,
		service.clock.Now().UTC(),
		service.config.MinimumActivityUpdateInterval,
	)
	if errors.Is(err, ErrSessionNotUsable) || errors.Is(err, ErrSessionNotFound) {
		return Session{}, ErrInvalidSession
	}
	if err != nil {
		return Session{}, fmt.Errorf(
			"%w: verify session: %w",
			ErrAuthenticationUnavailable,
			err,
		)
	}
	return session, nil
}

func (service *AuthenticationService) available() error {
	if service == nil || service.store == nil || service.passwords == nil ||
		service.ids == nil || service.clock == nil || service.passwordSlots == nil {
		return ErrAuthenticationUnavailable
	}
	return nil
}

func (service *AuthenticationService) acquirePasswordSlot(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("%w: %w", ErrAuthenticationBusy, err)
	}
	select {
	case service.passwordSlots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("%w: %w", ErrAuthenticationBusy, ctx.Err())
	}
}

func (service *AuthenticationService) releasePasswordSlot() {
	<-service.passwordSlots
}

func (service *AuthenticationService) newID(kind string) (string, error) {
	id, err := service.ids.NewID()
	if err != nil {
		return "", fmt.Errorf(
			"%w: generate %s: %w",
			ErrIdentityIDGenerationFailed,
			kind,
			err,
		)
	}
	if err := validateUUID(kind+"_id", id); err != nil {
		return "", fmt.Errorf("%w: invalid generated %s", ErrIdentityIDGenerationFailed, kind)
	}
	return id, nil
}

// passwordChangeRequired reads the durable credential policy on every authenticated
// request. Accounts without a password credential retain their existing session flow.
func (service *AuthenticationService) passwordChangeRequired(ctx context.Context, userID UserID) (bool, error) {
	credential, err := service.store.FindActivePasswordCredential(ctx, userID)
	if errors.Is(err, ErrCredentialNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("%w: load credential policy: %w", ErrAuthenticationUnavailable, err)
	}
	return credential.MustChangeAtNextLogin, nil
}
