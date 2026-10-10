package identity

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

const (
	authTestUserID       UserID       = "11111111-1111-4111-8111-111111111111"
	authTestCredentialID CredentialID = "22222222-2222-4222-8222-222222222222"
	authTestFamilyID     string       = "33333333-3333-4333-8333-333333333333"
	authTestSessionID    string       = "44444444-4444-4444-8444-444444444444"
	authTestRefreshID    string       = "55555555-5555-4555-8555-555555555555"
)

type authenticationStoreStub struct {
	user               User
	credential         Credential
	findLoginErr       error
	commitResult       CreatedSession
	commitErr          error
	commits            []LoginCommit
	verifiedSession    Session
	verifyErr          error
	verifyInterval     time.Duration
	verifyCSRF         CSRFSecret
	verifyBrowserErr   error
	rotateResult       CreatedSession
	rotateErr          error
	rotations          []RotateSessionParams
	revokeErr          error
	revokeCalls        int
	revocationReason   string
	findUser           User
	findUserErr        error
	passwordCredential Credential
	findPasswordErr    error
	changedCredential  Credential
	changedRevoked     int64
	changeErr          error
	passwordChanges    int
}

func (store *authenticationStoreStub) VerifyBrowserMutation(
	_ context.Context,
	_ SessionSecret,
	csrfSecret CSRFSecret,
	_ time.Time,
	interval time.Duration,
) (Session, error) {
	store.verifyCSRF = csrfSecret
	store.verifyInterval = interval
	if store.verifyBrowserErr != nil {
		return Session{}, store.verifyBrowserErr
	}
	return store.verifiedSession, nil
}

func (store *authenticationStoreStub) FindLoginIdentity(
	context.Context,
	string,
) (User, Credential, error) {
	return store.user, store.credential, store.findLoginErr
}

func (store *authenticationStoreStub) CommitLogin(
	_ context.Context,
	commit LoginCommit,
) (CreatedSession, error) {
	store.commits = append(store.commits, commit)
	return store.commitResult, store.commitErr
}

func (store *authenticationStoreStub) VerifySession(
	_ context.Context,
	_ SessionSecret,
	_ time.Time,
	interval time.Duration,
) (Session, error) {
	store.verifyInterval = interval
	return store.verifiedSession, store.verifyErr
}

func (store *authenticationStoreStub) RotateSession(
	_ context.Context,
	params RotateSessionParams,
) (CreatedSession, error) {
	store.rotations = append(store.rotations, params)
	return store.rotateResult, store.rotateErr
}

func (store *authenticationStoreStub) RevokeSession(
	_ context.Context,
	_ SessionSecret,
	_ time.Time,
	reason string,
) error {
	store.revokeCalls++
	store.revocationReason = reason
	return store.revokeErr
}

func (store *authenticationStoreStub) FindUserByID(
	context.Context,
	UserID,
) (User, error) {
	return store.findUser, store.findUserErr
}

func (store *authenticationStoreStub) FindActivePasswordCredential(
	context.Context,
	UserID,
) (Credential, error) {
	return store.passwordCredential, store.findPasswordErr
}

func (store *authenticationStoreStub) CommitFirstLoginPasswordChange(
	_ context.Context,
	credential Credential,
	_ time.Time,
	_ time.Time,
) (Credential, int64, error) {
	store.passwordChanges++
	if store.changeErr != nil {
		return Credential{}, 0, store.changeErr
	}
	if store.changedCredential.ID == "" {
		store.changedCredential = credential
	}
	return store.changedCredential, store.changedRevoked, nil
}

type passwordEngineStub struct {
	verification PasswordVerification
	verifyErr    error
	hashErr      error
	hashCalls    int
	verifyCalls  int
	algorithms   []PasswordAlgorithm
	hashes       []PasswordHash
}

func (engine *passwordEngineStub) Hash([]byte) (PasswordHash, error) {
	engine.hashCalls++
	if engine.hashErr != nil {
		return PasswordHash{}, engine.hashErr
	}
	return mustAuthenticationHash("$argon2id$v=19$m=19456,t=2,p=1$c2FsdA$aGFzaA"), nil
}

func (engine *passwordEngineStub) Verify(
	_ []byte,
	algorithm PasswordAlgorithm,
	hash PasswordHash,
) (PasswordVerification, error) {
	engine.verifyCalls++
	engine.algorithms = append(engine.algorithms, algorithm)
	engine.hashes = append(engine.hashes, hash)
	return engine.verification, engine.verifyErr
}

type sequenceIDGenerator struct {
	ids []string
	err error
}

func (generator *sequenceIDGenerator) NewID() (string, error) {
	if generator.err != nil {
		return "", generator.err
	}
	if len(generator.ids) == 0 {
		return "", errors.New("ID sequence exhausted")
	}
	id := generator.ids[0]
	generator.ids = generator.ids[1:]
	return id, nil
}

type fixedAuthenticationClock struct {
	now time.Time
}

func (clock *fixedAuthenticationClock) Now() time.Time { return clock.now }

func TestLoginUpgradesHashAndCommitsSessionAtomically(t *testing.T) {
	now := time.Date(2026, 7, 22, 10, 0, 0, 0, time.UTC)
	user, credential := authenticationFixtures(t, now.Add(-time.Hour))
	store := &authenticationStoreStub{
		user:       user,
		credential: credential,
		commitResult: CreatedSession{Session: Session{
			ID: SessionID(authTestSessionID),
		}},
	}
	passwords := &passwordEngineStub{verification: PasswordVerification{
		Verified:    true,
		NeedsRehash: true,
	}}
	service := newAuthenticationServiceForTest(
		t,
		store,
		passwords,
		&sequenceIDGenerator{ids: []string{authTestFamilyID, authTestSessionID}},
		&fixedAuthenticationClock{now: now},
		DefaultAuthenticationConfig(),
	)

	result, err := service.Login(context.Background(), LoginInput{
		Email:     " USER@example.com ",
		Password:  []byte("correct horse battery staple"),
		ClientIP:  "192.0.2.10",
		UserAgent: "Kybern authentication unit test",
	})
	if err != nil {
		t.Fatalf("Login() error = %v", err)
	}
	if !result.PasswordHashUpgraded || !result.MustChangePassword {
		t.Errorf("Login() flags = %+v", result)
	}
	if passwords.hashCalls != 2 {
		t.Errorf("Hash() calls = %d, want dummy initialization plus upgrade", passwords.hashCalls)
	}
	if len(store.commits) != 1 {
		t.Fatalf("CommitLogin() calls = %d, want 1", len(store.commits))
	}
	commit := store.commits[0]
	if commit.Credential.PasswordAlgorithm != PasswordAlgorithmArgon2id ||
		commit.Credential.LastVerifiedAt == nil ||
		!commit.Credential.LastVerifiedAt.Equal(now) {
		t.Errorf("committed credential = %+v", commit.Credential)
	}
	if commit.ExpectedCredentialUpdatedAt != credential.UpdatedAt {
		t.Errorf("expected credential version = %v", commit.ExpectedCredentialUpdatedAt)
	}
	if commit.Session.FamilyID != SessionFamilyID(authTestFamilyID) ||
		commit.Session.SessionID != SessionID(authTestSessionID) ||
		commit.Session.IdleExpiresAt != now.Add(30*time.Minute) ||
		commit.Session.AbsoluteExpiresAt != now.Add(12*time.Hour) {
		t.Errorf("committed session = %+v", commit.Session)
	}
}

func TestAuthenticationConfigRejectsUnsafeResourceSettings(t *testing.T) {
	for _, mutate := range []func(*AuthenticationConfig){
		func(config *AuthenticationConfig) { config.IdleTimeout = 0 },
		func(config *AuthenticationConfig) { config.AbsoluteTimeout = 0 },
		func(config *AuthenticationConfig) {
			config.IdleTimeout = config.AbsoluteTimeout + time.Second
		},
		func(config *AuthenticationConfig) {
			config.MinimumActivityUpdateInterval = -time.Second
		},
		func(config *AuthenticationConfig) {
			config.MaxConcurrentPasswordVerifications = 0
		},
		func(config *AuthenticationConfig) {
			config.MaxConcurrentPasswordVerifications =
				maximumConcurrentPasswordVerifications + 1
		},
	} {
		config := DefaultAuthenticationConfig()
		mutate(&config)
		if err := config.Validate(); !errors.Is(err, ErrInvalidModel) {
			t.Errorf("Validate() error = %v, want ErrInvalidModel", err)
		}
	}
}

func TestChangeFirstLoginPasswordReplacesHashAndRevokesSessions(t *testing.T) {
	now := time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC)
	_, credential := authenticationFixtures(t, now.Add(-time.Hour))
	credential.MustChangeAtNextLogin = true
	store := &authenticationStoreStub{
		passwordCredential: credential,
		changedRevoked:     2,
	}
	passwords := &passwordEngineStub{verification: PasswordVerification{Verified: true}}
	service := newAuthenticationServiceForTest(
		t, store, passwords, &sequenceIDGenerator{},
		&fixedAuthenticationClock{now: now}, DefaultAuthenticationConfig(),
	)
	result, err := service.ChangeFirstLoginPassword(
		context.Background(),
		FirstLoginPasswordChangeInput{
			UserID:          credential.UserID,
			CurrentPassword: []byte("temporary-invitation-password"),
			NewPassword:     []byte("ember-lantern-garden-84"),
		},
	)
	if err != nil {
		t.Fatalf("ChangeFirstLoginPassword() error = %v", err)
	}
	if result.Credential.MustChangeAtNextLogin || result.RevokedSessions != 2 ||
		result.Credential.PasswordAlgorithm != PasswordAlgorithmArgon2id ||
		result.Credential.LastVerifiedAt == nil ||
		!result.Credential.LastVerifiedAt.Equal(now) {
		t.Errorf("ChangeFirstLoginPassword() result = %+v", result)
	}
	if store.passwordChanges != 1 || passwords.verifyCalls != 1 || passwords.hashCalls != 2 {
		t.Errorf(
			"change/verify/hash calls = %d/%d/%d",
			store.passwordChanges, passwords.verifyCalls, passwords.hashCalls,
		)
	}
}

func TestChangeFirstLoginPasswordRejectsInvalidState(t *testing.T) {
	now := time.Date(2026, 7, 28, 12, 0, 0, 0, time.UTC)
	_, credential := authenticationFixtures(t, now.Add(-time.Hour))
	tests := []struct {
		name         string
		credential   Credential
		verification PasswordVerification
		current      string
		newPassword  string
		want         error
	}{
		{
			name: "change not required",
			credential: func() Credential {
				value := credential
				value.MustChangeAtNextLogin = false
				return value
			}(),
			current:     "temporary-invitation-password",
			newPassword: "ember-lantern-garden-84",
			want:        ErrPasswordChangeNotRequired,
		},
		{
			name: "wrong current password",
			credential: func() Credential {
				value := credential
				value.MustChangeAtNextLogin = true
				return value
			}(),
			current:     "wrong-current-password",
			newPassword: "ember-lantern-garden-84",
			want:        ErrInvalidCurrentPassword,
		},
		{
			name: "password reuse",
			credential: func() Credential {
				value := credential
				value.MustChangeAtNextLogin = true
				return value
			}(),
			current:     "same-password-value",
			newPassword: "same-password-value",
			want:        ErrPasswordReuse,
		},
		{
			name: "compromised replacement",
			credential: func() Credential {
				value := credential
				value.MustChangeAtNextLogin = true
				return value
			}(),
			current:     "temporary-invitation-password",
			newPassword: "passwordpassword",
			want:        ErrCompromisedPassword,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store := &authenticationStoreStub{passwordCredential: test.credential}
			passwords := &passwordEngineStub{verification: test.verification}
			service := newAuthenticationServiceForTest(
				t, store, passwords, &sequenceIDGenerator{},
				&fixedAuthenticationClock{now: now}, DefaultAuthenticationConfig(),
			)
			_, err := service.ChangeFirstLoginPassword(
				context.Background(),
				FirstLoginPasswordChangeInput{
					UserID:          test.credential.UserID,
					CurrentPassword: []byte(test.current),
					NewPassword:     []byte(test.newPassword),
				},
			)
			if !errors.Is(err, test.want) || store.passwordChanges != 0 {
				t.Errorf("result error/changes = %v/%d, want %v/0", err, store.passwordChanges, test.want)
			}
		})
	}
}

func TestLoginUsesOneGenericRejectionAndDummyVerification(t *testing.T) {
	now := time.Date(2026, 7, 22, 10, 0, 0, 0, time.UTC)
	activeUser, activeCredential := authenticationFixtures(t, now.Add(-time.Hour))
	suspendedUser := activeUser
	suspendedUser.Status = UserStatusSuspended

	tests := []struct {
		name         string
		email        string
		store        *authenticationStoreStub
		verification PasswordVerification
		wantDummy    bool
	}{
		{
			name:      "unknown account",
			email:     "missing@example.com",
			store:     &authenticationStoreStub{findLoginErr: ErrUserNotFound},
			wantDummy: true,
		},
		{
			name:      "invalid email syntax",
			email:     "not-an-email",
			store:     &authenticationStoreStub{},
			wantDummy: true,
		},
		{
			name:         "wrong password",
			email:        activeUser.Email,
			store:        &authenticationStoreStub{user: activeUser, credential: activeCredential},
			verification: PasswordVerification{},
		},
		{
			name:         "suspended account with correct password",
			email:        activeUser.Email,
			store:        &authenticationStoreStub{user: suspendedUser, credential: activeCredential},
			verification: PasswordVerification{Verified: true},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			passwords := &passwordEngineStub{verification: test.verification}
			service := newAuthenticationServiceForTest(
				t,
				test.store,
				passwords,
				&sequenceIDGenerator{},
				&fixedAuthenticationClock{now: now},
				DefaultAuthenticationConfig(),
			)
			_, err := service.Login(context.Background(), LoginInput{
				Email: test.email, Password: []byte("password"),
			})
			if !errors.Is(err, ErrInvalidCredentials) {
				t.Fatalf("Login() error = %v, want ErrInvalidCredentials", err)
			}
			if passwords.verifyCalls != 1 {
				t.Errorf("Verify() calls = %d, want 1", passwords.verifyCalls)
			}
			if test.wantDummy && passwords.algorithms[0] != PasswordAlgorithmArgon2id {
				t.Errorf("dummy algorithm = %q", passwords.algorithms[0])
			}
			if len(test.store.commits) != 0 {
				t.Error("rejected login committed state")
			}
		})
	}
}

func TestLoginMapsConcurrentCredentialChange(t *testing.T) {
	now := time.Date(2026, 7, 22, 10, 0, 0, 0, time.UTC)
	user, credential := authenticationFixtures(t, now.Add(-time.Hour))
	store := &authenticationStoreStub{
		user: user, credential: credential, commitErr: ErrConcurrentRepositoryUpdate,
	}
	service := newAuthenticationServiceForTest(
		t,
		store,
		&passwordEngineStub{verification: PasswordVerification{Verified: true}},
		&sequenceIDGenerator{ids: []string{authTestFamilyID, authTestSessionID}},
		&fixedAuthenticationClock{now: now},
		DefaultAuthenticationConfig(),
	)
	_, err := service.Login(context.Background(), LoginInput{
		Email: user.Email, Password: []byte("password"),
	})
	if !errors.Is(err, ErrAuthenticationConflict) {
		t.Fatalf("Login() error = %v, want ErrAuthenticationConflict", err)
	}
}

func TestRefreshMapsInvalidAndReplayOutcomes(t *testing.T) {
	now := time.Date(2026, 7, 22, 10, 0, 0, 0, time.UTC)
	secret := mustAuthenticationSessionSecret(t)

	tests := []struct {
		name     string
		raw      string
		storeErr error
		wantErr  error
	}{
		{name: "malformed", raw: "invalid", wantErr: ErrInvalidSession},
		{name: "expired", raw: secret.Encoded(), storeErr: ErrSessionNotUsable, wantErr: ErrInvalidSession},
		{name: "replay", raw: secret.Encoded(), storeErr: ErrSessionReplayDetected, wantErr: ErrSessionReplayDetected},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store := &authenticationStoreStub{rotateErr: test.storeErr}
			service := newAuthenticationServiceForTest(
				t,
				store,
				&passwordEngineStub{},
				&sequenceIDGenerator{ids: []string{authTestRefreshID}},
				&fixedAuthenticationClock{now: now},
				DefaultAuthenticationConfig(),
			)
			_, err := service.Refresh(context.Background(), RefreshInput{
				SessionSecret: test.raw,
			})
			if !errors.Is(err, test.wantErr) {
				t.Fatalf("Refresh() error = %v, want %v", err, test.wantErr)
			}
		})
	}
}

func TestRefreshRotatesWithANewIdleDeadline(t *testing.T) {
	now := time.Date(2026, 7, 22, 10, 0, 0, 0, time.UTC)
	secret := mustAuthenticationSessionSecret(t)
	store := &authenticationStoreStub{rotateResult: CreatedSession{Session: Session{
		ID: SessionID(authTestRefreshID),
	}}}
	service := newAuthenticationServiceForTest(
		t,
		store,
		&passwordEngineStub{},
		&sequenceIDGenerator{ids: []string{authTestRefreshID}},
		&fixedAuthenticationClock{now: now},
		DefaultAuthenticationConfig(),
	)
	_, err := service.Refresh(context.Background(), RefreshInput{
		SessionSecret: secret.Encoded(), ClientIP: "192.0.2.2", UserAgent: "test",
	})
	if err != nil {
		t.Fatalf("Refresh() error = %v", err)
	}
	if len(store.rotations) != 1 ||
		store.rotations[0].ReplacementSessionID != SessionID(authTestRefreshID) ||
		store.rotations[0].IdleExpiresAt != now.Add(30*time.Minute) {
		t.Errorf("RotateSession() params = %+v", store.rotations)
	}
}

func TestLogoutIsIdempotentForUnknownOrRevokedSessions(t *testing.T) {
	now := time.Date(2026, 7, 22, 10, 0, 0, 0, time.UTC)
	for _, test := range []struct {
		name     string
		raw      string
		storeErr error
		calls    int
	}{
		{name: "malformed", raw: "invalid", calls: 0},
		{name: "already revoked", raw: mustAuthenticationSessionSecret(t).Encoded(), storeErr: ErrSessionNotUsable, calls: 1},
	} {
		t.Run(test.name, func(t *testing.T) {
			store := &authenticationStoreStub{revokeErr: test.storeErr}
			service := newAuthenticationServiceForTest(
				t,
				store,
				&passwordEngineStub{},
				&sequenceIDGenerator{},
				&fixedAuthenticationClock{now: now},
				DefaultAuthenticationConfig(),
			)
			if err := service.Logout(context.Background(), test.raw); err != nil {
				t.Fatalf("Logout() error = %v", err)
			}
			if store.revokeCalls != test.calls {
				t.Errorf("RevokeSession() calls = %d, want %d", store.revokeCalls, test.calls)
			}
			if test.calls == 1 && store.revocationReason != sessionRevocationReasonLogout {
				t.Errorf("revocation reason = %q", store.revocationReason)
			}
		})
	}
}

func TestCurrentUserAndPrincipalUseAuthoritativeSessionVerification(t *testing.T) {
	now := time.Date(2026, 7, 22, 10, 0, 0, 0, time.UTC)
	user, _ := authenticationFixtures(t, now.Add(-time.Hour))
	secret := mustAuthenticationSessionSecret(t)
	store := &authenticationStoreStub{
		verifiedSession:    Session{ID: SessionID(authTestSessionID), UserID: user.ID},
		findUser:           user,
		passwordCredential: Credential{MustChangeAtNextLogin: true},
	}
	service := newAuthenticationServiceForTest(
		t,
		store,
		&passwordEngineStub{},
		&sequenceIDGenerator{},
		&fixedAuthenticationClock{now: now},
		DefaultAuthenticationConfig(),
	)
	principal, err := service.VerifySession(context.Background(), secret.Encoded())
	if err != nil || principal.UserID != user.ID ||
		principal.SessionID != SessionID(authTestSessionID) || !principal.MustChangePassword {
		t.Fatalf("VerifySession() = %+v, %v", principal, err)
	}
	current, err := service.CurrentUser(context.Background(), secret.Encoded())
	if err != nil || current.User.ID != user.ID || current.SessionID != principal.SessionID || !current.MustChangePassword {
		t.Fatalf("CurrentUser() = %+v, %v", current, err)
	}
	if store.verifyInterval != 5*time.Minute {
		t.Errorf("activity update interval = %v", store.verifyInterval)
	}
}

func TestBrowserMutationVerifiesSessionBoundCSRFDigest(t *testing.T) {
	now := time.Date(2026, 7, 22, 10, 0, 0, 0, time.UTC)
	sessionSecret, csrfSecret, err := NewSessionSecretGenerator().Generate()
	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}
	store := &authenticationStoreStub{verifiedSession: Session{
		ID: SessionID(authTestSessionID), UserID: authTestUserID,
	}}
	service := newAuthenticationServiceForTest(
		t, store, &passwordEngineStub{}, &sequenceIDGenerator{},
		&fixedAuthenticationClock{now: now}, DefaultAuthenticationConfig(),
	)
	principal, err := service.VerifyBrowserMutation(
		context.Background(), sessionSecret.Encoded(), csrfSecret.Encoded(),
	)
	if err != nil || principal.UserID != authTestUserID {
		t.Fatalf("VerifyBrowserMutation() = %+v, %v", principal, err)
	}
	if store.verifyCSRF.Encoded() != csrfSecret.Encoded() {
		t.Fatal("authentication service did not pass CSRF secret to the store")
	}
	_, wrongCSRF, err := NewSessionSecretGenerator().Generate()
	if err != nil {
		t.Fatalf("Generate() wrong CSRF error = %v", err)
	}
	store.verifyBrowserErr = ErrInvalidCSRF
	_, err = service.VerifyBrowserMutation(
		context.Background(), sessionSecret.Encoded(), wrongCSRF.Encoded(),
	)
	if !errors.Is(err, ErrInvalidCSRF) {
		t.Fatalf("wrong CSRF error = %v, want ErrInvalidCSRF", err)
	}
}

type blockingPasswordEngine struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

func (engine *blockingPasswordEngine) Hash([]byte) (PasswordHash, error) {
	return mustAuthenticationHash("$argon2id$v=19$m=19456,t=2,p=1$c2FsdA$aGFzaA"), nil
}

func (engine *blockingPasswordEngine) Verify(
	[]byte,
	PasswordAlgorithm,
	PasswordHash,
) (PasswordVerification, error) {
	engine.once.Do(func() { close(engine.started) })
	<-engine.release
	return PasswordVerification{}, nil
}

func TestPasswordVerificationConcurrencyIsBoundedAndContextAware(t *testing.T) {
	now := time.Date(2026, 7, 22, 10, 0, 0, 0, time.UTC)
	user, credential := authenticationFixtures(t, now.Add(-time.Hour))
	store := &authenticationStoreStub{user: user, credential: credential}
	passwords := &blockingPasswordEngine{
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	config := DefaultAuthenticationConfig()
	config.MaxConcurrentPasswordVerifications = 1
	service := newAuthenticationServiceForTest(
		t,
		store,
		passwords,
		&sequenceIDGenerator{},
		&fixedAuthenticationClock{now: now},
		config,
	)
	firstDone := make(chan error, 1)
	go func() {
		_, err := service.Login(context.Background(), LoginInput{
			Email: user.Email, Password: []byte("password"),
		})
		firstDone <- err
	}()
	<-passwords.started

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := service.Login(ctx, LoginInput{
		Email: user.Email, Password: []byte("password"),
	})
	if !errors.Is(err, ErrAuthenticationBusy) || !errors.Is(err, context.Canceled) {
		t.Errorf("second Login() error = %v", err)
	}
	close(passwords.release)
	if err := <-firstDone; !errors.Is(err, ErrInvalidCredentials) {
		t.Errorf("first Login() error = %v", err)
	}
}

func authenticationFixtures(t *testing.T, createdAt time.Time) (User, Credential) {
	t.Helper()
	user, err := NewUser(authTestUserID, "user@example.com", createdAt)
	if err != nil {
		t.Fatalf("NewUser() error = %v", err)
	}
	user.Status = UserStatusActive
	user.StatusChangedAt = createdAt
	credential, err := NewPasswordCredential(NewPasswordCredentialParams{
		ID:                    authTestCredentialID,
		UserID:                user.ID,
		Algorithm:             PasswordAlgorithmBcrypt,
		EncodedHash:           "$2a$10$012345678901234567890u012345678901234567890123456789012",
		MustChangeAtNextLogin: true,
		CreatedAt:             createdAt,
	})
	if err != nil {
		t.Fatalf("NewPasswordCredential() error = %v", err)
	}
	return user, credential
}

func mustAuthenticationHash(encoded string) PasswordHash {
	hash, err := NewPasswordHash(encoded)
	if err != nil {
		panic(err)
	}
	return hash
}

func mustAuthenticationSessionSecret(t *testing.T) SessionSecret {
	t.Helper()
	secret, _, err := NewSessionSecretGenerator().Generate()
	if err != nil {
		t.Fatalf("Generate() session secret error = %v", err)
	}
	return secret
}

func newAuthenticationServiceForTest(
	t *testing.T,
	store AuthenticationStore,
	passwords PasswordEngine,
	ids IdentityIDGenerator,
	clock AuthenticationClock,
	config AuthenticationConfig,
) *AuthenticationService {
	t.Helper()
	service, err := NewAuthenticationService(store, passwords, ids, clock, config)
	if err != nil {
		t.Fatalf("NewAuthenticationService() error = %v", err)
	}
	return service
}
