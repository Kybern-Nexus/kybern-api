package identity

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

const recoveryTestSecretID = "91111111-1111-4111-8111-111111111111"

func TestRecoveryRequestsAreNonEnumeratingAndPurposeBound(t *testing.T) {
	now := testTime()
	user, credential := authenticationFixtures(t, now.Add(-time.Hour))
	store := &recoveryStoreStub{issueUser: user}
	token := invitationTestToken()
	service, err := NewRecoveryService(
		store,
		&passwordEngineStub{},
		&sequenceIDGenerator{ids: []string{
			recoveryTestSecretID,
			invitationTestSecretID,
			recoveryTestSecretID,
			invitationTestSecretID,
		}},
		&invitationTokenGeneratorStub{token: token},
		&fixedAuthenticationClock{now: now},
		DefaultRecoveryConfig(),
	)
	if err != nil {
		t.Fatalf("construct recovery service: %v", err)
	}
	store.issueSecret = recoveryTestSecret(
		t, user.ID, OneTimeSecretID(recoveryTestSecretID),
		OneTimeSecretPurposePasswordReset, token, now,
		DefaultRecoveryConfig().PasswordResetTTL,
	)
	passwordDelivery, err := service.RequestPasswordReset(
		context.Background(), " LOGIN@Example.com ",
	)
	if err != nil {
		t.Fatalf("request password reset: %v", err)
	}
	if passwordDelivery == nil || passwordDelivery.UserID != user.ID ||
		passwordDelivery.SecretID != store.issueSecret.ID ||
		passwordDelivery.Token.Encoded() != token.Encoded() ||
		store.normalizedEmail != "login@example.com" ||
		store.issue.Purpose != OneTimeSecretPurposePasswordReset {
		t.Fatalf("password reset delivery/store = %+v / %+v", passwordDelivery, store)
	}
	if _, err := json.Marshal(passwordDelivery); !errors.Is(
		err, ErrSensitiveValueSerialization,
	) {
		t.Fatalf("password delivery JSON error = %v", err)
	}

	store.issueSecret = recoveryTestSecret(
		t, user.ID, OneTimeSecretID(invitationTestSecretID),
		OneTimeSecretPurposeEmailVerification, token, now,
		DefaultRecoveryConfig().EmailVerificationTTL,
	)
	emailDelivery, err := service.RequestEmailVerification(
		context.Background(), " LOGIN@example.com ",
	)
	if err != nil {
		t.Fatalf("request email verification: %v", err)
	}
	if emailDelivery == nil || emailDelivery.UserID != user.ID ||
		store.issue.Purpose != OneTimeSecretPurposeEmailVerification {
		t.Fatalf("email verification delivery/store = %+v / %+v", emailDelivery, store)
	}

	store.issueErr = errRecoverySubjectNotEligible
	passwordDelivery, err = service.RequestPasswordReset(
		context.Background(), "missing@example.com",
	)
	if err != nil || passwordDelivery != nil {
		t.Fatalf("ineligible password request = %+v, %v", passwordDelivery, err)
	}
	emailDelivery, err = service.RequestEmailVerification(
		context.Background(), "missing@example.com",
	)
	if err != nil || emailDelivery != nil {
		t.Fatalf("ineligible email request = %+v, %v", emailDelivery, err)
	}
	_ = credential
}

func TestRecoveryRevokesFailedPasswordResetDelivery(t *testing.T) {
	now := testTime()
	user, _ := authenticationFixtures(t, now.Add(-time.Hour))
	token := invitationTestToken()
	secret := recoveryTestSecret(
		t, user.ID, OneTimeSecretID(recoveryTestSecretID),
		OneTimeSecretPurposePasswordReset, token, now, time.Hour,
	)
	store := &recoveryStoreStub{issueUser: user, issueSecret: secret}
	service, err := NewRecoveryService(
		store, &passwordEngineStub{},
		&sequenceIDGenerator{ids: []string{recoveryTestSecretID}},
		&invitationTokenGeneratorStub{token: token},
		&sequenceRecoveryClock{times: []time.Time{now, now.Add(time.Minute)}},
		DefaultRecoveryConfig(),
	)
	if err != nil {
		t.Fatalf("construct recovery service: %v", err)
	}
	delivery, err := service.RequestPasswordReset(context.Background(), user.Email)
	if err != nil || delivery == nil {
		t.Fatalf("RequestPasswordReset() = %+v, %v", delivery, err)
	}
	if err := service.RevokePasswordResetDelivery(
		context.Background(), *delivery, "notification_delivery_failed",
	); err != nil {
		t.Fatalf("RevokePasswordResetDelivery() error = %v", err)
	}
	digest, _ := token.Digest()
	if store.revokedSecretID != secret.ID || store.revokedUserID != user.ID ||
		store.revokedDigest != digest ||
		!store.revokedAt.Equal(now.Add(time.Minute)) ||
		store.revocationReason != "notification_delivery_failed" {
		t.Fatalf("revocation store call = %+v", store)
	}
}

func TestPasswordSetupIssuesAndRevokesFirstCredentialDelivery(t *testing.T) {
	now := testTime()
	user, _ := authenticationFixtures(t, now.Add(-time.Hour))
	token := invitationTestToken()
	secret := recoveryTestSecret(
		t, user.ID, OneTimeSecretID(recoveryTestSecretID),
		OneTimeSecretPurposePasswordSetup, token, now,
		DefaultRecoveryConfig().PasswordSetupTTL,
	)
	store := &recoveryStoreStub{issueUser: user, issueSecret: secret}
	service, err := NewRecoveryService(
		store, &passwordEngineStub{},
		&sequenceIDGenerator{ids: []string{recoveryTestSecretID, recoveryTestSecretID}},
		&invitationTokenGeneratorStub{token: token},
		&sequenceRecoveryClock{times: []time.Time{
			now, now.Add(time.Minute), now.Add(2 * time.Minute),
		}},
		DefaultRecoveryConfig(),
	)
	if err != nil {
		t.Fatalf("construct recovery service: %v", err)
	}
	delivery, err := service.RequestPasswordSetup(
		context.Background(), " USER@Example.com ",
	)
	if err != nil || delivery == nil {
		t.Fatalf("RequestPasswordSetup() = %+v, %v", delivery, err)
	}
	if store.normalizedEmail != "user@example.com" ||
		store.issue.Purpose != OneTimeSecretPurposePasswordSetup ||
		!store.issue.ExpiresAt.Equal(now.Add(DefaultRecoveryConfig().PasswordSetupTTL)) {
		t.Fatalf("password setup issue = %+v", store.issue)
	}
	if _, err := json.Marshal(delivery); !errors.Is(
		err, ErrSensitiveValueSerialization,
	) {
		t.Fatalf("password setup delivery JSON error = %v", err)
	}
	if err := service.RevokePasswordSetupDelivery(
		context.Background(), *delivery, "notification_delivery_failed",
	); err != nil {
		t.Fatalf("RevokePasswordSetupDelivery() error = %v", err)
	}
	digest, _ := token.Digest()
	if store.revokedSecretID != secret.ID || store.revokedUserID != user.ID ||
		store.revokedDigest != digest ||
		!store.revokedAt.Equal(now.Add(time.Minute)) ||
		store.revocationReason != "notification_delivery_failed" {
		t.Fatalf("password setup revocation store call = %+v", store)
	}

	store.issueErr = errRecoverySubjectNotEligible
	delivery, err = service.RequestPasswordSetup(
		context.Background(), "existing@example.com",
	)
	if err != nil || delivery != nil {
		t.Fatalf("ineligible password setup request = %+v, %v", delivery, err)
	}
}

func TestPasswordSetupCompletionCreatesFirstCredentialAndMapsReplay(t *testing.T) {
	now := testTime()
	token := invitationTestToken()
	pending := recoveryPendingPasswordSetup(t, token, now)
	credentialID := CredentialID(invitationTestSecretID)
	credential, err := NewPasswordCredential(NewPasswordCredentialParams{
		ID: credentialID, UserID: pending.User.ID,
		Algorithm:   PasswordAlgorithmArgon2id,
		EncodedHash: "$argon2id$v=19$m=19456,t=2,p=1$c2FsdA$aGFzaA",
		CreatedAt:   now.Add(2 * time.Minute),
	})
	if err != nil {
		t.Fatalf("create completed setup credential: %v", err)
	}
	store := &recoveryStoreStub{
		pendingSetup:    pending,
		setupCompletion: PasswordSetupCompletion{Credential: credential},
	}
	passwords := &passwordEngineStub{}
	service, err := NewRecoveryService(
		store, passwords,
		&sequenceIDGenerator{ids: []string{string(credentialID)}},
		&invitationTokenGeneratorStub{token: token},
		&sequenceRecoveryClock{times: []time.Time{
			now.Add(time.Minute), now.Add(2 * time.Minute), now.Add(3 * time.Minute),
		}},
		DefaultRecoveryConfig(),
	)
	if err != nil {
		t.Fatalf("construct recovery service: %v", err)
	}
	completed, err := service.SetupPassword(
		context.Background(), token.Encoded(), []byte("orchid-summit-compass-57"),
	)
	if err != nil {
		t.Fatalf("SetupPassword() error = %v", err)
	}
	if completed.Credential.ID != credentialID || passwords.hashCalls != 1 ||
		store.setupCredentialID != credentialID || store.setupCompletedHash.empty() ||
		!store.setupCompletedAt.Equal(now.Add(2*time.Minute)) {
		t.Fatalf("password setup completion/store = %+v / %+v", completed, store)
	}

	if _, err := service.SetupPassword(
		context.Background(), "not-a-token", []byte("orchid-summit-compass-57"),
	); !errors.Is(err, ErrInvalidPasswordSetup) {
		t.Fatalf("malformed setup token error = %v", err)
	}
	store.findSetupErr = ErrOneTimeSecretNotUsable
	if _, err := service.SetupPassword(
		context.Background(), token.Encoded(), []byte("orchid-summit-compass-57"),
	); !errors.Is(err, ErrInvalidPasswordSetup) {
		t.Fatalf("replayed setup token error = %v", err)
	}
}

func TestRecoveryCompletionHashesAndMapsTokenFailures(t *testing.T) {
	now := testTime()
	token := invitationTestToken()
	pending := recoveryPendingPasswordReset(t, token, now)
	store := &recoveryStoreStub{
		pendingReset: pending,
		completion: PasswordResetCompletion{
			Credential: pending.Credential, RevokedSessions: 3,
		},
	}
	passwords := &passwordEngineStub{}
	service, err := NewRecoveryService(
		store,
		passwords,
		&sequenceIDGenerator{ids: []string{recoveryTestSecretID}},
		&invitationTokenGeneratorStub{token: token},
		&sequenceRecoveryClock{times: []time.Time{
			now.Add(time.Minute), now.Add(2 * time.Minute),
		}},
		DefaultRecoveryConfig(),
	)
	if err != nil {
		t.Fatalf("construct recovery service: %v", err)
	}
	completed, err := service.ResetPassword(
		context.Background(), token.Encoded(), []byte("orchid-summit-compass-57"),
	)
	if err != nil {
		t.Fatalf("reset password: %v", err)
	}
	if completed.RevokedSessions != 3 || passwords.hashCalls != 1 ||
		store.completedHash.empty() ||
		!store.resetCompletedAt.Equal(now.Add(2*time.Minute)) {
		t.Fatalf("password completion/hash calls = %+v / %d", completed, passwords.hashCalls)
	}

	_, err = service.ResetPassword(
		context.Background(), "not-a-token", []byte("orchid-summit-compass-57"),
	)
	if !errors.Is(err, ErrInvalidPasswordReset) {
		t.Fatalf("malformed reset error = %v", err)
	}
	store.findResetErr = ErrOneTimeSecretNotUsable
	_, err = service.ResetPassword(
		context.Background(), token.Encoded(), []byte("orchid-summit-compass-57"),
	)
	if !errors.Is(err, ErrInvalidPasswordReset) {
		t.Fatalf("unusable reset error = %v", err)
	}
}

func TestEmailVerificationCompletionMapsEveryUnusableToken(t *testing.T) {
	now := testTime()
	token := invitationTestToken()
	pending := recoveryPendingEmailVerification(t, token, now)
	verified := pending.User
	verifiedAt := now.Add(time.Minute)
	verified.Status = UserStatusActive
	verified.StatusChangedAt = verifiedAt
	verified.EmailVerifiedAt = &verifiedAt
	verified.UpdatedAt = verifiedAt
	store := &recoveryStoreStub{pendingVerification: pending, verifiedUser: verified}
	service, err := NewRecoveryService(
		store,
		&passwordEngineStub{},
		&sequenceIDGenerator{ids: []string{recoveryTestSecretID}},
		&invitationTokenGeneratorStub{token: token},
		&fixedAuthenticationClock{now: verifiedAt},
		DefaultRecoveryConfig(),
	)
	if err != nil {
		t.Fatalf("construct recovery service: %v", err)
	}
	user, err := service.VerifyEmail(context.Background(), token.Encoded())
	if err != nil || user.EmailVerifiedAt == nil || !user.CanAuthenticate() {
		t.Fatalf("verify email = %+v, %v", user, err)
	}
	store.findVerificationErr = ErrOneTimeSecretNotUsable
	_, err = service.VerifyEmail(context.Background(), token.Encoded())
	if !errors.Is(err, ErrInvalidEmailVerification) {
		t.Fatalf("unusable verification error = %v", err)
	}
}

func TestRecoveryConfigBoundsLifetimesAndPasswordCapacity(t *testing.T) {
	tests := []RecoveryConfig{
		{PasswordResetTTL: 0, PasswordSetupTTL: time.Hour, EmailVerificationTTL: time.Hour, MaxConcurrentPasswordOperations: 1},
		{PasswordResetTTL: maximumPasswordResetTTL + time.Second, PasswordSetupTTL: time.Hour, EmailVerificationTTL: time.Hour, MaxConcurrentPasswordOperations: 1},
		{PasswordResetTTL: time.Hour, PasswordSetupTTL: 0, EmailVerificationTTL: time.Hour, MaxConcurrentPasswordOperations: 1},
		{PasswordResetTTL: time.Hour, PasswordSetupTTL: maximumPasswordSetupTTL + time.Second, EmailVerificationTTL: time.Hour, MaxConcurrentPasswordOperations: 1},
		{PasswordResetTTL: time.Hour, PasswordSetupTTL: time.Hour, EmailVerificationTTL: 0, MaxConcurrentPasswordOperations: 1},
		{PasswordResetTTL: time.Hour, PasswordSetupTTL: time.Hour, EmailVerificationTTL: maximumEmailVerificationTTL + time.Second, MaxConcurrentPasswordOperations: 1},
		{PasswordResetTTL: time.Hour, PasswordSetupTTL: time.Hour, EmailVerificationTTL: time.Hour, MaxConcurrentPasswordOperations: 0},
		{PasswordResetTTL: time.Hour, PasswordSetupTTL: time.Hour, EmailVerificationTTL: time.Hour, MaxConcurrentPasswordOperations: maximumConcurrentPasswordVerifications + 1},
	}
	for _, config := range tests {
		if err := config.Validate(); err == nil {
			t.Errorf("RecoveryConfig.Validate(%+v) succeeded", config)
		}
	}
	if err := DefaultRecoveryConfig().Validate(); err != nil {
		t.Fatalf("default recovery config: %v", err)
	}
}

type recoveryStoreStub struct {
	issueUser               User
	issueSecret             OneTimeSecret
	issueErr                error
	normalizedEmail         string
	issue                   RecoverySecretIssue
	pendingReset            PendingPasswordReset
	findResetErr            error
	completedHash           PasswordHash
	resetCompletedAt        time.Time
	completion              PasswordResetCompletion
	completeResetErr        error
	revokedSecretID         OneTimeSecretID
	revokedUserID           UserID
	revokedDigest           SecretDigest
	revokedAt               time.Time
	revocationReason        string
	revokeResetErr          error
	pendingSetup            PendingPasswordSetup
	findSetupErr            error
	setupCredentialID       CredentialID
	setupCompletedHash      PasswordHash
	setupCompletedAt        time.Time
	setupCompletion         PasswordSetupCompletion
	completeSetupErr        error
	revokeSetupErr          error
	pendingVerification     PendingEmailVerification
	findVerificationErr     error
	verifiedUser            User
	completeVerificationErr error
}

func (store *recoveryStoreStub) IssuePasswordReset(
	_ context.Context,
	normalizedEmail string,
	issue RecoverySecretIssue,
) (User, OneTimeSecret, error) {
	store.normalizedEmail = normalizedEmail
	store.issue = issue
	return store.issueUser, store.issueSecret, store.issueErr
}

func (store *recoveryStoreStub) FindPendingPasswordReset(
	_ context.Context,
	_ SecretDigest,
	_ time.Time,
) (PendingPasswordReset, error) {
	return store.pendingReset, store.findResetErr
}

func (store *recoveryStoreStub) CompletePasswordReset(
	_ context.Context,
	_ PendingPasswordReset,
	hash PasswordHash,
	completedAt time.Time,
) (PasswordResetCompletion, error) {
	store.completedHash = hash
	store.resetCompletedAt = completedAt
	return store.completion, store.completeResetErr
}

func (store *recoveryStoreStub) RevokePasswordReset(
	_ context.Context,
	secretID OneTimeSecretID,
	userID UserID,
	digest SecretDigest,
	revokedAt time.Time,
	reason string,
) error {
	store.revokedSecretID = secretID
	store.revokedUserID = userID
	store.revokedDigest = digest
	store.revokedAt = revokedAt
	store.revocationReason = reason
	return store.revokeResetErr
}

func (store *recoveryStoreStub) IssuePasswordSetup(
	_ context.Context,
	normalizedEmail string,
	issue RecoverySecretIssue,
) (User, OneTimeSecret, error) {
	store.normalizedEmail = normalizedEmail
	store.issue = issue
	return store.issueUser, store.issueSecret, store.issueErr
}

func (store *recoveryStoreStub) FindPendingPasswordSetup(
	_ context.Context,
	_ SecretDigest,
	_ time.Time,
) (PendingPasswordSetup, error) {
	return store.pendingSetup, store.findSetupErr
}

func (store *recoveryStoreStub) CompletePasswordSetup(
	_ context.Context,
	_ PendingPasswordSetup,
	credentialID CredentialID,
	hash PasswordHash,
	completedAt time.Time,
) (PasswordSetupCompletion, error) {
	store.setupCredentialID = credentialID
	store.setupCompletedHash = hash
	store.setupCompletedAt = completedAt
	return store.setupCompletion, store.completeSetupErr
}

func (store *recoveryStoreStub) RevokePasswordSetup(
	_ context.Context,
	secretID OneTimeSecretID,
	userID UserID,
	digest SecretDigest,
	revokedAt time.Time,
	reason string,
) error {
	store.revokedSecretID = secretID
	store.revokedUserID = userID
	store.revokedDigest = digest
	store.revokedAt = revokedAt
	store.revocationReason = reason
	return store.revokeSetupErr
}

type sequenceRecoveryClock struct {
	times []time.Time
}

func (clock *sequenceRecoveryClock) Now() time.Time {
	if len(clock.times) == 0 {
		return time.Time{}
	}
	now := clock.times[0]
	clock.times = clock.times[1:]
	return now
}

func (store *recoveryStoreStub) IssueEmailVerification(
	_ context.Context,
	normalizedEmail string,
	issue RecoverySecretIssue,
) (User, OneTimeSecret, error) {
	store.normalizedEmail = normalizedEmail
	store.issue = issue
	return store.issueUser, store.issueSecret, store.issueErr
}

func (store *recoveryStoreStub) FindPendingEmailVerification(
	_ context.Context,
	_ SecretDigest,
	_ time.Time,
) (PendingEmailVerification, error) {
	return store.pendingVerification, store.findVerificationErr
}

func (store *recoveryStoreStub) CompleteEmailVerification(
	_ context.Context,
	_ PendingEmailVerification,
	_ time.Time,
) (User, error) {
	return store.verifiedUser, store.completeVerificationErr
}

func recoveryTestSecret(
	t *testing.T,
	userID UserID,
	id OneTimeSecretID,
	purpose OneTimeSecretPurpose,
	token OneTimeSecretToken,
	createdAt time.Time,
	ttl time.Duration,
) OneTimeSecret {
	t.Helper()
	digest, err := token.Digest()
	if err != nil {
		t.Fatalf("digest recovery token: %v", err)
	}
	secret := OneTimeSecret{
		ID: id, UserID: userID, Purpose: purpose, Digest: digest,
		Status: OneTimeSecretStatusActive, ExpiresAt: createdAt.Add(ttl),
		CreatedAt: createdAt, UpdatedAt: createdAt,
	}
	if err := secret.Validate(); err != nil {
		t.Fatalf("validate recovery secret: %v", err)
	}
	return secret
}

func recoveryPendingPasswordReset(
	t *testing.T,
	token OneTimeSecretToken,
	createdAt time.Time,
) PendingPasswordReset {
	t.Helper()
	user, credential := authenticationFixtures(t, createdAt.Add(-time.Hour))
	secret := recoveryTestSecret(
		t, user.ID, OneTimeSecretID(recoveryTestSecretID),
		OneTimeSecretPurposePasswordReset, token, createdAt, time.Hour,
	)
	return PendingPasswordReset{
		Secret: secret, User: user, Credential: credential,
		Binding: PasswordResetBinding{
			OneTimeSecretID: secret.ID, UserID: user.ID,
			CredentialID: credential.ID, CredentialUpdatedAt: credential.UpdatedAt,
			NormalizedEmail: user.NormalizedEmail, CreatedAt: createdAt,
		},
	}
}

func recoveryPendingPasswordSetup(
	t *testing.T,
	token OneTimeSecretToken,
	createdAt time.Time,
) PendingPasswordSetup {
	t.Helper()
	user, _ := authenticationFixtures(t, createdAt.Add(-time.Hour))
	verifiedAt := createdAt.Add(-30 * time.Minute)
	user.EmailVerifiedAt = &verifiedAt
	user.UpdatedAt = verifiedAt
	secret := recoveryTestSecret(
		t, user.ID, OneTimeSecretID(recoveryTestSecretID),
		OneTimeSecretPurposePasswordSetup, token, createdAt, time.Hour,
	)
	return PendingPasswordSetup{
		Secret: secret, User: user,
		Binding: PasswordSetupBinding{
			OneTimeSecretID: secret.ID, UserID: user.ID,
			NormalizedEmail: user.NormalizedEmail, CreatedAt: createdAt,
		},
	}
}

func recoveryPendingEmailVerification(
	t *testing.T,
	token OneTimeSecretToken,
	createdAt time.Time,
) PendingEmailVerification {
	t.Helper()
	user, err := NewUser(
		UserID(authTestUserID), "login@example.com", createdAt.Add(-time.Hour),
	)
	if err != nil {
		t.Fatalf("create verification user: %v", err)
	}
	secret := recoveryTestSecret(
		t, user.ID, OneTimeSecretID(recoveryTestSecretID),
		OneTimeSecretPurposeEmailVerification, token, createdAt, time.Hour,
	)
	return PendingEmailVerification{
		Secret: secret, User: user,
		Binding: EmailVerificationBinding{
			OneTimeSecretID: secret.ID, UserID: user.ID,
			NormalizedEmail: user.NormalizedEmail, CreatedAt: createdAt,
		},
	}
}
