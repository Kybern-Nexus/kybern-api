package identity

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const (
	maximumPasswordResetTTL     = 24 * time.Hour
	maximumPasswordSetupTTL     = 7 * 24 * time.Hour
	maximumEmailVerificationTTL = 7 * 24 * time.Hour
)

var (
	ErrRecoveryUnavailable  = errors.New("identity recovery service is unavailable")
	ErrInvalidPasswordReset = errors.New(
		"identity password reset is invalid or expired",
	)
	ErrInvalidPasswordSetup = errors.New(
		"identity password setup is invalid or expired",
	)
	ErrInvalidEmailVerification = errors.New(
		"identity email verification is invalid or expired",
	)
	errRecoverySubjectNotEligible = errors.New(
		"identity recovery subject is not eligible",
	)
)

type RecoveryConfig struct {
	PasswordResetTTL                time.Duration
	PasswordSetupTTL                time.Duration
	EmailVerificationTTL            time.Duration
	MaxConcurrentPasswordOperations int
}

func DefaultRecoveryConfig() RecoveryConfig {
	return RecoveryConfig{
		PasswordResetTTL:                30 * time.Minute,
		PasswordSetupTTL:                24 * time.Hour,
		EmailVerificationTTL:            24 * time.Hour,
		MaxConcurrentPasswordOperations: 4,
	}
}

func (config RecoveryConfig) Validate() error {
	switch {
	case config.PasswordResetTTL <= 0:
		return invalidField("password_reset_ttl", "must be greater than zero")
	case config.PasswordResetTTL > maximumPasswordResetTTL:
		return invalidField("password_reset_ttl", "exceeds the 24-hour maximum")
	case config.PasswordSetupTTL <= 0:
		return invalidField("password_setup_ttl", "must be greater than zero")
	case config.PasswordSetupTTL > maximumPasswordSetupTTL:
		return invalidField("password_setup_ttl", "exceeds the seven-day maximum")
	case config.EmailVerificationTTL <= 0:
		return invalidField("email_verification_ttl", "must be greater than zero")
	case config.EmailVerificationTTL > maximumEmailVerificationTTL:
		return invalidField(
			"email_verification_ttl",
			"exceeds the seven-day maximum",
		)
	case config.MaxConcurrentPasswordOperations < 1:
		return invalidField(
			"max_concurrent_password_operations",
			"must be greater than zero",
		)
	case config.MaxConcurrentPasswordOperations > maximumConcurrentPasswordVerifications:
		return invalidField(
			"max_concurrent_password_operations",
			"exceeds the process-safety maximum",
		)
	default:
		return nil
	}
}

type RecoverySecretIssue struct {
	ID        OneTimeSecretID
	Digest    SecretDigest
	Purpose   OneTimeSecretPurpose
	IssuedAt  time.Time
	ExpiresAt time.Time
}

func (issue RecoverySecretIssue) Validate() error {
	if err := validateOneTimeSecretID(issue.ID); err != nil {
		return err
	}
	if issue.Digest.empty() {
		return invalidField("secret_digest", "is required")
	}
	if issue.Purpose != OneTimeSecretPurposePasswordReset &&
		issue.Purpose != OneTimeSecretPurposePasswordSetup &&
		issue.Purpose != OneTimeSecretPurposeEmailVerification {
		return invalidField("one_time_secret_purpose", "is unsupported for recovery")
	}
	if err := validateTime("issued_at", issue.IssuedAt); err != nil {
		return err
	}
	if !issue.ExpiresAt.After(issue.IssuedAt) {
		return invalidField("expires_at", "must follow issued_at")
	}
	return nil
}

type PasswordResetBinding struct {
	OneTimeSecretID     OneTimeSecretID
	UserID              UserID
	CredentialID        CredentialID
	CredentialUpdatedAt time.Time
	NormalizedEmail     string
	CreatedAt           time.Time
}

func (binding PasswordResetBinding) Validate() error {
	if err := validateOneTimeSecretID(binding.OneTimeSecretID); err != nil {
		return err
	}
	if err := validateUserID(binding.UserID); err != nil {
		return err
	}
	if err := validateCredentialID(binding.CredentialID); err != nil {
		return err
	}
	if _, err := NormalizeEmail(binding.NormalizedEmail); err != nil {
		return err
	}
	if binding.NormalizedEmail != normalizeEmailUnchecked(binding.NormalizedEmail) {
		return invalidField("normalized_email", "must be normalized")
	}
	if err := validateTime("credential_updated_at", binding.CredentialUpdatedAt); err != nil {
		return err
	}
	return validateTime("created_at", binding.CreatedAt)
}

type EmailVerificationBinding struct {
	OneTimeSecretID OneTimeSecretID
	UserID          UserID
	NormalizedEmail string
	CreatedAt       time.Time
}

type PasswordSetupBinding struct {
	OneTimeSecretID OneTimeSecretID
	UserID          UserID
	NormalizedEmail string
	CreatedAt       time.Time
}

func (binding PasswordSetupBinding) Validate() error {
	if err := validateOneTimeSecretID(binding.OneTimeSecretID); err != nil {
		return err
	}
	if err := validateUserID(binding.UserID); err != nil {
		return err
	}
	if _, err := NormalizeEmail(binding.NormalizedEmail); err != nil {
		return err
	}
	if binding.NormalizedEmail != normalizeEmailUnchecked(binding.NormalizedEmail) {
		return invalidField("normalized_email", "must be normalized")
	}
	return validateTime("created_at", binding.CreatedAt)
}

func (binding EmailVerificationBinding) Validate() error {
	if err := validateOneTimeSecretID(binding.OneTimeSecretID); err != nil {
		return err
	}
	if err := validateUserID(binding.UserID); err != nil {
		return err
	}
	if _, err := NormalizeEmail(binding.NormalizedEmail); err != nil {
		return err
	}
	if binding.NormalizedEmail != normalizeEmailUnchecked(binding.NormalizedEmail) {
		return invalidField("normalized_email", "must be normalized")
	}
	return validateTime("created_at", binding.CreatedAt)
}

func normalizeEmailUnchecked(value string) string {
	normalized, _ := NormalizeEmail(value)
	return normalized
}

type PendingPasswordReset struct {
	Secret     OneTimeSecret
	User       User
	Credential Credential
	Binding    PasswordResetBinding
}

type PendingEmailVerification struct {
	Secret  OneTimeSecret
	User    User
	Binding EmailVerificationBinding
}

type PendingPasswordSetup struct {
	Secret  OneTimeSecret
	User    User
	Binding PasswordSetupBinding
}

type PasswordResetCompletion struct {
	Credential      Credential
	RevokedSessions int64
}

type PasswordSetupCompletion struct {
	Credential Credential
}

type PasswordResetDelivery struct {
	SecretID  OneTimeSecretID
	UserID    UserID
	Email     string
	ExpiresAt time.Time
	Token     OneTimeSecretToken
}

type PasswordSetupDelivery struct {
	SecretID  OneTimeSecretID
	UserID    UserID
	Email     string
	ExpiresAt time.Time
	Token     OneTimeSecretToken
}

type EmailVerificationDelivery struct {
	UserID    UserID
	Email     string
	ExpiresAt time.Time
	Token     OneTimeSecretToken
}

type RecoveryStore interface {
	IssuePasswordReset(
		ctx context.Context,
		normalizedEmail string,
		issue RecoverySecretIssue,
	) (User, OneTimeSecret, error)
	FindPendingPasswordReset(
		ctx context.Context,
		digest SecretDigest,
		at time.Time,
	) (PendingPasswordReset, error)
	CompletePasswordReset(
		ctx context.Context,
		pending PendingPasswordReset,
		hash PasswordHash,
		completedAt time.Time,
	) (PasswordResetCompletion, error)
	RevokePasswordReset(
		ctx context.Context,
		secretID OneTimeSecretID,
		userID UserID,
		digest SecretDigest,
		revokedAt time.Time,
		reason string,
	) error
	IssuePasswordSetup(
		ctx context.Context,
		normalizedEmail string,
		issue RecoverySecretIssue,
	) (User, OneTimeSecret, error)
	FindPendingPasswordSetup(
		ctx context.Context,
		digest SecretDigest,
		at time.Time,
	) (PendingPasswordSetup, error)
	CompletePasswordSetup(
		ctx context.Context,
		pending PendingPasswordSetup,
		credentialID CredentialID,
		hash PasswordHash,
		completedAt time.Time,
	) (PasswordSetupCompletion, error)
	RevokePasswordSetup(
		ctx context.Context,
		secretID OneTimeSecretID,
		userID UserID,
		digest SecretDigest,
		revokedAt time.Time,
		reason string,
	) error
	IssueEmailVerification(
		ctx context.Context,
		normalizedEmail string,
		issue RecoverySecretIssue,
	) (User, OneTimeSecret, error)
	FindPendingEmailVerification(
		ctx context.Context,
		digest SecretDigest,
		at time.Time,
	) (PendingEmailVerification, error)
	CompleteEmailVerification(
		ctx context.Context,
		pending PendingEmailVerification,
		completedAt time.Time,
	) (User, error)
}

type RecoveryService struct {
	store          RecoveryStore
	passwords      PasswordEngine
	passwordPolicy PasswordPolicy
	ids            IdentityIDGenerator
	tokens         InvitationTokenGenerator
	clock          AuthenticationClock
	config         RecoveryConfig
	passwordSlots  chan struct{}
}

func NewRecoveryService(
	store RecoveryStore,
	passwords PasswordEngine,
	ids IdentityIDGenerator,
	tokens InvitationTokenGenerator,
	clock AuthenticationClock,
	config RecoveryConfig,
) (*RecoveryService, error) {
	if store == nil || passwords == nil || ids == nil || tokens == nil || clock == nil {
		return nil, ErrRecoveryUnavailable
	}
	if err := config.Validate(); err != nil {
		return nil, err
	}
	return &RecoveryService{
		store: store, passwords: passwords, passwordPolicy: NewPasswordPolicy(),
		ids: ids, tokens: tokens, clock: clock, config: config,
		passwordSlots: make(chan struct{}, config.MaxConcurrentPasswordOperations),
	}, nil
}

func NewPostgreSQLRecoveryService(
	db SessionDatabase,
	config RecoveryConfig,
) (*RecoveryService, error) {
	if db == nil {
		return nil, ErrRecoveryUnavailable
	}
	return NewRecoveryService(
		NewPostgreSQLRecoveryStore(db),
		NewPasswordHasher(),
		randomIdentityIDGenerator{},
		NewOneTimeSecretGenerator(),
		utcAuthenticationClock{},
		config,
	)
}

func (service *RecoveryService) RequestPasswordReset(
	ctx context.Context,
	email string,
) (*PasswordResetDelivery, error) {
	if err := service.available(); err != nil {
		return nil, err
	}
	normalizedEmail, err := NormalizeEmail(email)
	if err != nil {
		return nil, err
	}
	issue, token, err := service.newIssue(OneTimeSecretPurposePasswordReset)
	if err != nil {
		return nil, err
	}
	user, secret, err := service.store.IssuePasswordReset(ctx, normalizedEmail, issue)
	if errors.Is(err, errRecoverySubjectNotEligible) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: issue password reset: %w", ErrRecoveryUnavailable, err)
	}
	return &PasswordResetDelivery{
		SecretID: secret.ID, UserID: user.ID, Email: user.Email,
		ExpiresAt: secret.ExpiresAt, Token: token,
	}, nil
}

// RevokePasswordResetDelivery invalidates an issued raw token after its
// delivery handoff fails. It prevents an undisclosed setup link from remaining
// usable while the owning outbox event waits for a fresh retry.
func (service *RecoveryService) RevokePasswordResetDelivery(
	ctx context.Context,
	delivery PasswordResetDelivery,
	reason string,
) error {
	if err := service.available(); err != nil {
		return err
	}
	if err := validateOneTimeSecretID(delivery.SecretID); err != nil {
		return err
	}
	if err := validateUserID(delivery.UserID); err != nil {
		return err
	}
	if _, err := NormalizeEmail(delivery.Email); err != nil {
		return err
	}
	if delivery.ExpiresAt.IsZero() {
		return invalidField("expires_at", "is required")
	}
	if err := validateReason("revocation_reason", reason); err != nil {
		return err
	}
	digest, err := delivery.Token.Digest()
	if err != nil {
		return err
	}
	revokedAt := service.clock.Now().UTC()
	if revokedAt.IsZero() {
		return ErrRecoveryUnavailable
	}
	if err := service.store.RevokePasswordReset(
		ctx, delivery.SecretID, delivery.UserID, digest, revokedAt, reason,
	); err != nil {
		return fmt.Errorf("%w: revoke password reset delivery: %w", ErrRecoveryUnavailable, err)
	}
	return nil
}

func (service *RecoveryService) ResetPassword(
	ctx context.Context,
	encodedToken string,
	newPassword []byte,
) (PasswordResetCompletion, error) {
	if err := service.available(); err != nil {
		return PasswordResetCompletion{}, err
	}
	token, digest, err := parseRecoveryToken(encodedToken)
	if err != nil {
		return PasswordResetCompletion{}, ErrInvalidPasswordReset
	}
	_ = token
	evaluatedAt := service.clock.Now().UTC()
	pending, err := service.store.FindPendingPasswordReset(ctx, digest, evaluatedAt)
	if err != nil {
		return PasswordResetCompletion{}, service.passwordResetError("find", err)
	}
	if err := service.passwordPolicy.Validate(newPassword); err != nil {
		return PasswordResetCompletion{}, err
	}
	if err := service.acquirePasswordSlot(ctx); err != nil {
		return PasswordResetCompletion{}, err
	}
	hash, err := service.passwords.Hash(newPassword)
	service.releasePasswordSlot()
	if err != nil {
		return PasswordResetCompletion{}, fmt.Errorf(
			"%w: hash reset password: %w", ErrRecoveryUnavailable, err,
		)
	}
	completedAt := service.clock.Now().UTC()
	completed, err := service.store.CompletePasswordReset(
		ctx, pending, hash, completedAt,
	)
	if err != nil {
		return PasswordResetCompletion{}, service.passwordResetError("complete", err)
	}
	return completed, nil
}

// RequestPasswordSetup issues the first password credential setup link for an
// active, verified subject that does not already own an active password
// credential. Existing credential owners deliberately receive no setup link.
func (service *RecoveryService) RequestPasswordSetup(
	ctx context.Context,
	email string,
) (*PasswordSetupDelivery, error) {
	if err := service.available(); err != nil {
		return nil, err
	}
	normalizedEmail, err := NormalizeEmail(email)
	if err != nil {
		return nil, err
	}
	issue, token, err := service.newIssue(OneTimeSecretPurposePasswordSetup)
	if err != nil {
		return nil, err
	}
	user, secret, err := service.store.IssuePasswordSetup(ctx, normalizedEmail, issue)
	if errors.Is(err, errRecoverySubjectNotEligible) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: issue password setup: %w", ErrRecoveryUnavailable, err)
	}
	return &PasswordSetupDelivery{
		SecretID: secret.ID, UserID: user.ID, Email: user.Email,
		ExpiresAt: secret.ExpiresAt, Token: token,
	}, nil
}

func (service *RecoveryService) RevokePasswordSetupDelivery(
	ctx context.Context,
	delivery PasswordSetupDelivery,
	reason string,
) error {
	if err := service.available(); err != nil {
		return err
	}
	if err := validateOneTimeSecretID(delivery.SecretID); err != nil {
		return err
	}
	if err := validateUserID(delivery.UserID); err != nil {
		return err
	}
	if _, err := NormalizeEmail(delivery.Email); err != nil {
		return err
	}
	if delivery.ExpiresAt.IsZero() {
		return invalidField("expires_at", "is required")
	}
	if err := validateReason("revocation_reason", reason); err != nil {
		return err
	}
	digest, err := delivery.Token.Digest()
	if err != nil {
		return err
	}
	revokedAt := service.clock.Now().UTC()
	if revokedAt.IsZero() {
		return ErrRecoveryUnavailable
	}
	if err := service.store.RevokePasswordSetup(
		ctx, delivery.SecretID, delivery.UserID, digest, revokedAt, reason,
	); err != nil {
		return fmt.Errorf("%w: revoke password setup delivery: %w", ErrRecoveryUnavailable, err)
	}
	return nil
}

func (service *RecoveryService) SetupPassword(
	ctx context.Context,
	encodedToken string,
	newPassword []byte,
) (PasswordSetupCompletion, error) {
	if err := service.available(); err != nil {
		return PasswordSetupCompletion{}, err
	}
	_, digest, err := parseRecoveryToken(encodedToken)
	if err != nil {
		return PasswordSetupCompletion{}, ErrInvalidPasswordSetup
	}
	evaluatedAt := service.clock.Now().UTC()
	pending, err := service.store.FindPendingPasswordSetup(ctx, digest, evaluatedAt)
	if err != nil {
		return PasswordSetupCompletion{}, service.passwordSetupError("find", err)
	}
	if err := service.passwordPolicy.Validate(newPassword); err != nil {
		return PasswordSetupCompletion{}, err
	}
	if err := service.acquirePasswordSlot(ctx); err != nil {
		return PasswordSetupCompletion{}, err
	}
	hash, err := service.passwords.Hash(newPassword)
	service.releasePasswordSlot()
	if err != nil {
		return PasswordSetupCompletion{}, fmt.Errorf(
			"%w: hash setup password: %w", ErrRecoveryUnavailable, err,
		)
	}
	credentialID, err := service.ids.NewID()
	if err != nil || !isCanonicalUUID(credentialID) {
		return PasswordSetupCompletion{}, fmt.Errorf(
			"%w: generate setup credential ID", ErrRecoveryUnavailable,
		)
	}
	completedAt := service.clock.Now().UTC()
	completed, err := service.store.CompletePasswordSetup(
		ctx, pending, CredentialID(credentialID), hash, completedAt,
	)
	if err != nil {
		return PasswordSetupCompletion{}, service.passwordSetupError("complete", err)
	}
	return completed, nil
}

func (service *RecoveryService) RequestEmailVerification(
	ctx context.Context,
	email string,
) (*EmailVerificationDelivery, error) {
	if err := service.available(); err != nil {
		return nil, err
	}
	normalizedEmail, err := NormalizeEmail(email)
	if err != nil {
		return nil, err
	}
	issue, token, err := service.newIssue(OneTimeSecretPurposeEmailVerification)
	if err != nil {
		return nil, err
	}
	user, secret, err := service.store.IssueEmailVerification(ctx, normalizedEmail, issue)
	if errors.Is(err, errRecoverySubjectNotEligible) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf(
			"%w: issue email verification: %w", ErrRecoveryUnavailable, err,
		)
	}
	return &EmailVerificationDelivery{
		UserID: user.ID, Email: user.Email, ExpiresAt: secret.ExpiresAt, Token: token,
	}, nil
}

func (service *RecoveryService) VerifyEmail(
	ctx context.Context,
	encodedToken string,
) (User, error) {
	if err := service.available(); err != nil {
		return User{}, err
	}
	_, digest, err := parseRecoveryToken(encodedToken)
	if err != nil {
		return User{}, ErrInvalidEmailVerification
	}
	evaluatedAt := service.clock.Now().UTC()
	pending, err := service.store.FindPendingEmailVerification(ctx, digest, evaluatedAt)
	if err != nil {
		return User{}, service.emailVerificationError("find", err)
	}
	completedAt := service.clock.Now().UTC()
	user, err := service.store.CompleteEmailVerification(ctx, pending, completedAt)
	if err != nil {
		return User{}, service.emailVerificationError("complete", err)
	}
	return user, nil
}

func (service *RecoveryService) newIssue(
	purpose OneTimeSecretPurpose,
) (RecoverySecretIssue, OneTimeSecretToken, error) {
	now := service.clock.Now().UTC()
	if now.IsZero() {
		return RecoverySecretIssue{}, OneTimeSecretToken{}, ErrRecoveryUnavailable
	}
	id, err := service.ids.NewID()
	if err != nil || !isCanonicalUUID(id) {
		return RecoverySecretIssue{}, OneTimeSecretToken{}, fmt.Errorf(
			"%w: generate recovery secret ID", ErrRecoveryUnavailable,
		)
	}
	token, err := service.tokens.Generate()
	if err != nil {
		return RecoverySecretIssue{}, OneTimeSecretToken{}, fmt.Errorf(
			"%w: generate recovery token: %w", ErrRecoveryUnavailable, err,
		)
	}
	digest, err := token.Digest()
	if err != nil {
		return RecoverySecretIssue{}, OneTimeSecretToken{}, err
	}
	ttl := service.config.EmailVerificationTTL
	if purpose == OneTimeSecretPurposePasswordReset {
		ttl = service.config.PasswordResetTTL
	} else if purpose == OneTimeSecretPurposePasswordSetup {
		ttl = service.config.PasswordSetupTTL
	}
	issue := RecoverySecretIssue{
		ID: OneTimeSecretID(id), Digest: digest, Purpose: purpose,
		IssuedAt: now, ExpiresAt: now.Add(ttl),
	}
	if err := issue.Validate(); err != nil {
		return RecoverySecretIssue{}, OneTimeSecretToken{}, err
	}
	return issue, token, nil
}

func parseRecoveryToken(encoded string) (OneTimeSecretToken, SecretDigest, error) {
	token, err := NewOneTimeSecretToken(encoded)
	if err != nil {
		return OneTimeSecretToken{}, SecretDigest{}, err
	}
	digest, err := token.Digest()
	if err != nil {
		return OneTimeSecretToken{}, SecretDigest{}, err
	}
	return token, digest, nil
}

func (service *RecoveryService) passwordResetError(operation string, err error) error {
	if errors.Is(err, ErrOneTimeSecretNotFound) ||
		errors.Is(err, ErrOneTimeSecretNotUsable) ||
		errors.Is(err, ErrConcurrentRepositoryUpdate) ||
		errors.Is(err, errRecoverySubjectNotEligible) {
		return ErrInvalidPasswordReset
	}
	return fmt.Errorf("%w: %s password reset: %w", ErrRecoveryUnavailable, operation, err)
}

func (service *RecoveryService) passwordSetupError(operation string, err error) error {
	if errors.Is(err, ErrOneTimeSecretNotFound) ||
		errors.Is(err, ErrOneTimeSecretNotUsable) ||
		errors.Is(err, ErrConcurrentRepositoryUpdate) ||
		errors.Is(err, ErrActivePasswordCredentialExists) ||
		errors.Is(err, errRecoverySubjectNotEligible) {
		return ErrInvalidPasswordSetup
	}
	return fmt.Errorf("%w: %s password setup: %w", ErrRecoveryUnavailable, operation, err)
}

func (service *RecoveryService) emailVerificationError(operation string, err error) error {
	if errors.Is(err, ErrOneTimeSecretNotFound) ||
		errors.Is(err, ErrOneTimeSecretNotUsable) ||
		errors.Is(err, ErrConcurrentRepositoryUpdate) ||
		errors.Is(err, errRecoverySubjectNotEligible) {
		return ErrInvalidEmailVerification
	}
	return fmt.Errorf(
		"%w: %s email verification: %w", ErrRecoveryUnavailable, operation, err,
	)
}

func (service *RecoveryService) available() error {
	if service == nil || service.store == nil || service.passwords == nil ||
		service.ids == nil || service.tokens == nil || service.clock == nil ||
		service.passwordSlots == nil {
		return ErrRecoveryUnavailable
	}
	return nil
}

func (service *RecoveryService) acquirePasswordSlot(ctx context.Context) error {
	select {
	case service.passwordSlots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("%w: %w", ErrAuthenticationBusy, ctx.Err())
	}
}

func (service *RecoveryService) releasePasswordSlot() {
	<-service.passwordSlots
}
