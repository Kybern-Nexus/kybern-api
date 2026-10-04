package identity_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

const (
	recoveryUserID          identity.UserID          = "a1111111-1111-4111-8111-111111111111"
	recoveryCredentialID    identity.CredentialID    = "a2222222-2222-4222-8222-222222222222"
	recoverySessionFamilyID identity.SessionFamilyID = "a3333333-3333-4333-8333-333333333333"
	recoverySessionID       identity.SessionID       = "a4444444-4444-4444-8444-444444444444"
	verificationUserID      identity.UserID          = "b1111111-1111-4111-8111-111111111111"
	staleEmailUserID        identity.UserID          = "c1111111-1111-4111-8111-111111111111"
	staleCredentialUserID   identity.UserID          = "d1111111-1111-4111-8111-111111111111"
	staleCredentialID       identity.CredentialID    = "d2222222-2222-4222-8222-222222222222"
	recoveryInviterID       identity.UserID          = "e1111111-1111-4111-8111-111111111111"
	recoveryInviteeID       identity.UserID          = "e2222222-2222-4222-8222-222222222222"
	recoveryInviteRoleID    identity.RoleID          = "e3333333-3333-4333-8333-333333333333"
	recoveryInviteSecretID  identity.OneTimeSecretID = "e4444444-4444-4444-8444-444444444444"
	expiredVerificationUser identity.UserID          = "f1111111-1111-4111-8111-111111111111"
	expiredVerificationID   string                   = "f2222222-2222-4222-8222-222222222222"
)

func TestRecoveryLifecycleAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(
		t, integration.WithMigrations(migrations.Files),
	)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	pool := testDatabase.OpenPool(t)
	baseTime := time.Now().UTC().Add(-5 * time.Minute).Truncate(time.Microsecond)

	users := identity.NewUserRepository(pool)
	credentials := identity.NewCredentialRepository(pool)
	oldPassword := []byte("amber-forest-compass-47")
	newPassword := []byte("violet-harbor-summit-83")
	defer clear(oldPassword)
	defer clear(newPassword)

	resetUser := createRecoveryUser(
		t, ctx, users, recoveryUserID, "reset@example.com", baseTime,
		identity.UserStatusActive, true,
	)
	resetCredential := createRecoveryCredential(
		t, ctx, credentials, recoveryCredentialID, resetUser.ID,
		oldPassword, baseTime.Add(time.Second), true,
	)
	oldSession := createRecoverySession(
		t, ctx, pool, resetUser.ID, resetCredential.ID, baseTime.Add(2*time.Second),
	)

	service, err := identity.NewPostgreSQLRecoveryService(
		pool, identity.DefaultRecoveryConfig(),
	)
	if err != nil {
		t.Fatalf("create PostgreSQL recovery service: %v", err)
	}
	failedDelivery, err := service.RequestPasswordReset(ctx, resetUser.Email)
	if err != nil || failedDelivery == nil {
		t.Fatalf("request failed-delivery password reset = %+v, %v", failedDelivery, err)
	}
	if err := service.RevokePasswordResetDelivery(
		ctx, *failedDelivery, "notification_delivery_failed",
	); err != nil {
		t.Fatalf("revoke failed-delivery password reset: %v", err)
	}
	assertRevokedRecoveryDelivery(t, ctx, pool, failedDelivery.Token)
	if _, err := service.ResetPassword(
		ctx, failedDelivery.Token.Encoded(), newPassword,
	); !errors.Is(err, identity.ErrInvalidPasswordReset) {
		t.Fatalf("revoked failed-delivery reset error = %v", err)
	}
	firstReset, err := service.RequestPasswordReset(ctx, " RESET@Example.com ")
	if err != nil || firstReset == nil {
		t.Fatalf("request first password reset = %+v, %v", firstReset, err)
	}
	secondReset, err := service.RequestPasswordReset(ctx, resetUser.Email)
	if err != nil || secondReset == nil {
		t.Fatalf("request replacement password reset = %+v, %v", secondReset, err)
	}
	assertRecoverySecretReplacement(
		t, ctx, pool, resetUser.ID, "password_reset",
		firstReset.Token, secondReset.Token, 3,
	)
	if _, err := service.VerifyEmail(ctx, secondReset.Token.Encoded()); !errors.Is(
		err, identity.ErrInvalidEmailVerification,
	) {
		t.Errorf("password-reset token accepted for email verification: %v", err)
	}

	completed := resetPasswordConcurrently(
		t, ctx, service, secondReset.Token.Encoded(), newPassword,
	)
	if completed.Credential.MustChangeAtNextLogin || completed.RevokedSessions != 1 {
		t.Errorf("password reset completion = %+v", completed)
	}
	if _, err := service.ResetPassword(
		ctx, firstReset.Token.Encoded(), newPassword,
	); !errors.Is(err, identity.ErrInvalidPasswordReset) {
		t.Errorf("superseded reset token error = %v", err)
	}
	if _, err := identity.NewSessionRepository(pool).Verify(
		ctx, oldSession.Secret, time.Now().UTC(),
	); !errors.Is(err, identity.ErrSessionNotUsable) {
		t.Errorf("pre-reset session verification error = %v", err)
	}
	assertPasswordReplacement(
		t, ctx, credentials, resetCredential.ID, oldPassword, newPassword,
	)
	assertFreshLoginAfterReset(t, ctx, pool, resetUser.Email, oldPassword, newPassword)

	verificationUser := createRecoveryUser(
		t, ctx, users, verificationUserID, "verify@example.com", baseTime,
		identity.UserStatusPending, false,
	)
	deliveries := requestEmailVerificationConcurrently(
		t, ctx, service, verificationUser.Email,
	)
	assertOneActiveRecoverySecret(
		t, ctx, pool, verificationUser.ID, "email_verification",
	)
	verified := verifyOneOfConcurrentDeliveries(t, ctx, service, deliveries)
	if verified.ID != verificationUser.ID || !verified.CanAuthenticate() ||
		verified.EmailVerifiedAt == nil {
		t.Errorf("verified pending user = %+v", verified)
	}
	if delivery, err := service.RequestEmailVerification(
		ctx, verificationUser.Email,
	); err != nil || delivery != nil {
		t.Errorf("already-verified request = %+v, %v", delivery, err)
	}
	if delivery, err := service.RequestPasswordReset(
		ctx, "missing@example.com",
	); err != nil || delivery != nil {
		t.Errorf("unknown password-reset request = %+v, %v", delivery, err)
	}
	if delivery, err := service.RequestEmailVerification(
		ctx, "missing@example.com",
	); err != nil || delivery != nil {
		t.Errorf("unknown verification request = %+v, %v", delivery, err)
	}

	assertEmailChangeInvalidatesVerification(
		t, ctx, pool, users, service, baseTime,
	)
	assertCredentialChangeInvalidatesReset(
		t, ctx, pool, users, credentials, service, baseTime,
	)
	assertInvitationPendingUserCannotVerify(
		t, ctx, pool, users, service, baseTime,
	)
	assertExpiredVerificationRejected(t, ctx, pool, users, baseTime)
	assertRecoverySecurityEvents(t, ctx, pool)
}

func assertRecoverySecurityEvents(
	t *testing.T,
	ctx context.Context,
	pool *database.Pool,
) {
	t.Helper()
	rows, err := pool.Query(ctx, `
		SELECT payload->>'operation', payload::text
		FROM shared.outbox_events
		WHERE event_type = $1`, identity.SecurityAuditEventType)
	if err != nil {
		t.Fatalf("query recovery security events: %v", err)
	}
	defer rows.Close()
	operations := make(map[string]bool)
	for rows.Next() {
		var operation, payload string
		if err := rows.Scan(&operation, &payload); err != nil {
			t.Fatalf("scan recovery security event: %v", err)
		}
		operations[operation] = true
		for _, sensitive := range []string{
			"reset@example.com", "verify@example.com",
			"amber-forest-compass-47", "violet-harbor-summit-83",
		} {
			if strings.Contains(payload, sensitive) {
				t.Errorf("recovery security payload contains %q: %s", sensitive, payload)
			}
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate recovery security events: %v", err)
	}
	for _, operation := range []string{
		"password_reset_request", "password_reset_confirm",
		"email_verification_request", "email_verification_confirm",
	} {
		if !operations[operation] {
			t.Errorf("missing recovery security operation %q in %v", operation, operations)
		}
	}
	for _, eventType := range []string{
		"identity.password.changed.v1", "identity.user.email_verified.v1",
	} {
		var count int
		if err := pool.QueryRow(
			ctx, `SELECT COUNT(*) FROM shared.outbox_events WHERE event_type = $1`,
			eventType,
		).Scan(&count); err != nil || count == 0 {
			t.Errorf("domain event %q count/error = %d/%v", eventType, count, err)
		}
	}
}

func createRecoveryUser(
	t *testing.T,
	ctx context.Context,
	repository *identity.UserRepository,
	id identity.UserID,
	email string,
	createdAt time.Time,
	status identity.UserStatus,
	verified bool,
) identity.User {
	t.Helper()
	user, err := identity.NewUser(id, email, createdAt)
	if err != nil {
		t.Fatalf("create recovery user: %v", err)
	}
	user.Status = status
	if status != identity.UserStatusPending {
		user.StatusChangedAt = createdAt.Add(time.Second)
		user.UpdatedAt = user.StatusChangedAt
	}
	if verified {
		verifiedAt := user.UpdatedAt
		user.EmailVerifiedAt = &verifiedAt
	}
	stored, err := repository.Create(ctx, user)
	if err != nil {
		t.Fatalf("store recovery user %s: %v", id, err)
	}
	return stored
}

func createRecoveryCredential(
	t *testing.T,
	ctx context.Context,
	repository *identity.CredentialRepository,
	id identity.CredentialID,
	userID identity.UserID,
	password []byte,
	createdAt time.Time,
	mustChange bool,
) identity.Credential {
	t.Helper()
	hash, err := identity.NewPasswordHasher().Hash(password)
	if err != nil {
		t.Fatalf("hash recovery credential password: %v", err)
	}
	credential, err := identity.NewPasswordCredential(
		identity.NewPasswordCredentialParams{
			ID: id, UserID: userID, Algorithm: identity.PasswordAlgorithmArgon2id,
			EncodedHash: hash.Encoded(), MustChangeAtNextLogin: mustChange,
			CreatedAt: createdAt,
		},
	)
	if err != nil {
		t.Fatalf("create recovery credential: %v", err)
	}
	stored, err := repository.Create(ctx, credential)
	if err != nil {
		t.Fatalf("store recovery credential: %v", err)
	}
	return stored
}

func createRecoverySession(
	t *testing.T,
	ctx context.Context,
	pool *database.Pool,
	userID identity.UserID,
	credentialID identity.CredentialID,
	createdAt time.Time,
) identity.CreatedSession {
	t.Helper()
	created, err := identity.NewSessionRepository(pool).Create(
		ctx,
		identity.CreateSessionParams{
			FamilyID: recoverySessionFamilyID, SessionID: recoverySessionID,
			UserID: userID, AuthenticatedBy: credentialID,
			ClientIP: "192.0.2.45", UserAgent: "IDN-011 recovery lifecycle",
			CreatedAt: createdAt, IdleExpiresAt: createdAt.Add(30 * time.Minute),
			AbsoluteExpiresAt: createdAt.Add(12 * time.Hour),
		},
	)
	if err != nil {
		t.Fatalf("create pre-reset session: %v", err)
	}
	return created
}

func assertRecoverySecretReplacement(
	t *testing.T,
	ctx context.Context,
	pool *database.Pool,
	userID identity.UserID,
	purpose string,
	first identity.OneTimeSecretToken,
	second identity.OneTimeSecretToken,
	wantDigestCount int,
) {
	t.Helper()
	firstDigest, _ := first.Digest()
	secondDigest, _ := second.Digest()
	firstBytes := firstDigest.Bytes()
	secondBytes := secondDigest.Bytes()
	defer clear(firstBytes)
	defer clear(secondBytes)
	var firstStatus, firstReason, secondStatus string
	var activeCount, digestLengths int
	err := pool.QueryRow(ctx, `
		SELECT
		    (SELECT status FROM auth.one_time_secrets WHERE secret_digest = $3),
		    (SELECT revocation_reason FROM auth.one_time_secrets WHERE secret_digest = $3),
		    (SELECT status FROM auth.one_time_secrets WHERE secret_digest = $4),
		    COUNT(*) FILTER (WHERE status = 'active'),
		    COUNT(*) FILTER (WHERE OCTET_LENGTH(secret_digest) = 32)
		FROM auth.one_time_secrets
		WHERE user_id = $1::uuid AND purpose = $2`,
		userID, purpose, firstBytes, secondBytes,
	).Scan(
		&firstStatus, &firstReason, &secondStatus, &activeCount, &digestLengths,
	)
	if err != nil {
		t.Fatalf("inspect replacement recovery secrets: %v", err)
	}
	if firstStatus != "revoked" || firstReason != "superseded" ||
		secondStatus != "active" || activeCount != 1 || digestLengths != wantDigestCount {
		t.Errorf(
			"replacement states/reason/active/digests = %s/%s/%s/%d/%d",
			firstStatus, firstReason, secondStatus, activeCount, digestLengths,
		)
	}
}

func assertRevokedRecoveryDelivery(
	t *testing.T,
	ctx context.Context,
	pool *database.Pool,
	token identity.OneTimeSecretToken,
) {
	t.Helper()
	digest, _ := token.Digest()
	digestBytes := digest.Bytes()
	defer clear(digestBytes)
	var status, reason string
	if err := pool.QueryRow(ctx, `
		SELECT status, revocation_reason
		FROM auth.one_time_secrets
		WHERE secret_digest = $1`, digestBytes,
	).Scan(&status, &reason); err != nil {
		t.Fatalf("query revoked recovery delivery: %v", err)
	}
	if status != "revoked" || reason != "notification_delivery_failed" {
		t.Fatalf("revoked recovery delivery = %s/%s", status, reason)
	}
}

func resetPasswordConcurrently(
	t *testing.T,
	ctx context.Context,
	service *identity.RecoveryService,
	token string,
	password []byte,
) identity.PasswordResetCompletion {
	t.Helper()
	const workers = 6
	start := make(chan struct{})
	results := make(chan identity.PasswordResetCompletion, workers)
	errorsChannel := make(chan error, workers)
	var successes atomic.Int32
	var invalid atomic.Int32
	var waitGroup sync.WaitGroup
	for worker := 0; worker < workers; worker++ {
		waitGroup.Add(1)
		go func() {
			defer waitGroup.Done()
			<-start
			result, err := service.ResetPassword(ctx, token, password)
			switch {
			case err == nil:
				successes.Add(1)
				results <- result
			case errors.Is(err, identity.ErrInvalidPasswordReset):
				invalid.Add(1)
			default:
				errorsChannel <- err
			}
		}()
	}
	close(start)
	waitGroup.Wait()
	close(results)
	close(errorsChannel)
	for err := range errorsChannel {
		t.Errorf("concurrent password reset error = %v", err)
	}
	if successes.Load() != 1 || invalid.Load() != workers-1 {
		t.Fatalf(
			"concurrent reset successes/invalid = %d/%d, want 1/%d",
			successes.Load(), invalid.Load(), workers-1,
		)
	}
	return <-results
}

func assertPasswordReplacement(
	t *testing.T,
	ctx context.Context,
	repository *identity.CredentialRepository,
	id identity.CredentialID,
	oldPassword []byte,
	newPassword []byte,
) {
	t.Helper()
	credential, err := repository.FindByID(ctx, id)
	if err != nil {
		t.Fatalf("reload reset credential: %v", err)
	}
	hasher := identity.NewPasswordHasher()
	oldResult, err := hasher.Verify(
		oldPassword, credential.PasswordAlgorithm, credential.PasswordHash,
	)
	if err != nil || oldResult.Verified {
		t.Errorf("old reset password verification = %+v, %v", oldResult, err)
	}
	newResult, err := hasher.Verify(
		newPassword, credential.PasswordAlgorithm, credential.PasswordHash,
	)
	if err != nil || !newResult.Verified || newResult.NeedsRehash ||
		credential.MustChangeAtNextLogin {
		t.Errorf("new reset password verification = %+v / %+v, %v", credential, newResult, err)
	}
}

func assertFreshLoginAfterReset(
	t *testing.T,
	ctx context.Context,
	pool *database.Pool,
	email string,
	oldPassword []byte,
	newPassword []byte,
) {
	t.Helper()
	authentication, err := identity.NewPostgreSQLAuthenticationService(
		pool, identity.DefaultAuthenticationConfig(),
	)
	if err != nil {
		t.Fatalf("create post-reset authentication service: %v", err)
	}
	_, err = authentication.Login(ctx, identity.LoginInput{
		Email: email, Password: oldPassword,
		ClientIP: "192.0.2.46", UserAgent: "IDN-011 old-password check",
	})
	if !errors.Is(err, identity.ErrInvalidCredentials) {
		t.Errorf("old-password login error = %v", err)
	}
	login, err := authentication.Login(ctx, identity.LoginInput{
		Email: email, Password: newPassword,
		ClientIP: "192.0.2.46", UserAgent: "IDN-011 fresh login",
	})
	if err != nil || login.MustChangePassword {
		t.Errorf("fresh post-reset login = %+v, %v", login, err)
	}
}

func requestEmailVerificationConcurrently(
	t *testing.T,
	ctx context.Context,
	service *identity.RecoveryService,
	email string,
) []*identity.EmailVerificationDelivery {
	t.Helper()
	const workers = 6
	start := make(chan struct{})
	results := make(chan *identity.EmailVerificationDelivery, workers)
	errorsChannel := make(chan error, workers)
	var waitGroup sync.WaitGroup
	for worker := 0; worker < workers; worker++ {
		waitGroup.Add(1)
		go func() {
			defer waitGroup.Done()
			<-start
			delivery, err := service.RequestEmailVerification(ctx, email)
			if err != nil {
				errorsChannel <- err
				return
			}
			if delivery == nil {
				errorsChannel <- errors.New("eligible verification request returned no delivery")
				return
			}
			results <- delivery
		}()
	}
	close(start)
	waitGroup.Wait()
	close(results)
	close(errorsChannel)
	for err := range errorsChannel {
		t.Errorf("concurrent verification request: %v", err)
	}
	deliveries := make([]*identity.EmailVerificationDelivery, 0, workers)
	for delivery := range results {
		deliveries = append(deliveries, delivery)
	}
	if len(deliveries) != workers {
		t.Fatalf("verification deliveries = %d, want %d", len(deliveries), workers)
	}
	return deliveries
}

func assertOneActiveRecoverySecret(
	t *testing.T,
	ctx context.Context,
	pool *database.Pool,
	userID identity.UserID,
	purpose string,
) {
	t.Helper()
	var count int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM auth.one_time_secrets
		WHERE user_id = $1::uuid AND purpose = $2 AND status = 'active'`,
		userID, purpose,
	).Scan(&count); err != nil {
		t.Fatalf("count active recovery secrets: %v", err)
	}
	if count != 1 {
		t.Errorf("active %s secrets = %d, want 1", purpose, count)
	}
}

func verifyOneOfConcurrentDeliveries(
	t *testing.T,
	ctx context.Context,
	service *identity.RecoveryService,
	deliveries []*identity.EmailVerificationDelivery,
) identity.User {
	t.Helper()
	start := make(chan struct{})
	results := make(chan identity.User, len(deliveries))
	errorsChannel := make(chan error, len(deliveries))
	var successes atomic.Int32
	var invalid atomic.Int32
	var waitGroup sync.WaitGroup
	for _, delivery := range deliveries {
		delivery := delivery
		waitGroup.Add(1)
		go func() {
			defer waitGroup.Done()
			<-start
			user, err := service.VerifyEmail(ctx, delivery.Token.Encoded())
			switch {
			case err == nil:
				successes.Add(1)
				results <- user
			case errors.Is(err, identity.ErrInvalidEmailVerification):
				invalid.Add(1)
			default:
				errorsChannel <- err
			}
		}()
	}
	close(start)
	waitGroup.Wait()
	close(results)
	close(errorsChannel)
	for err := range errorsChannel {
		t.Errorf("concurrent email verification error = %v", err)
	}
	if successes.Load() != 1 || invalid.Load() != int32(len(deliveries)-1) {
		t.Fatalf(
			"concurrent verification successes/invalid = %d/%d, want 1/%d",
			successes.Load(), invalid.Load(), len(deliveries)-1,
		)
	}
	return <-results
}

func assertEmailChangeInvalidatesVerification(
	t *testing.T,
	ctx context.Context,
	pool *database.Pool,
	users *identity.UserRepository,
	service *identity.RecoveryService,
	baseTime time.Time,
) {
	t.Helper()
	user := createRecoveryUser(
		t, ctx, users, staleEmailUserID, "old-address@example.com", baseTime,
		identity.UserStatusPending, false,
	)
	delivery, err := service.RequestEmailVerification(ctx, user.Email)
	if err != nil || delivery == nil {
		t.Fatalf("request stale-address verification = %+v, %v", delivery, err)
	}
	changedAt := time.Now().UTC().Truncate(time.Microsecond)
	user.Email = "new-address@example.com"
	user.NormalizedEmail = "new-address@example.com"
	user.UpdatedAt = changedAt
	if _, err := users.Update(ctx, user, user.CreatedAt); err != nil {
		t.Fatalf("change unverified email: %v", err)
	}
	if _, err := service.VerifyEmail(
		ctx, delivery.Token.Encoded(),
	); !errors.Is(err, identity.ErrInvalidEmailVerification) {
		t.Errorf("stale-address verification error = %v", err)
	}
	assertOneActiveRecoverySecret(t, ctx, pool, user.ID, "email_verification")
}

func assertCredentialChangeInvalidatesReset(
	t *testing.T,
	ctx context.Context,
	pool *database.Pool,
	users *identity.UserRepository,
	credentials *identity.CredentialRepository,
	service *identity.RecoveryService,
	baseTime time.Time,
) {
	t.Helper()
	user := createRecoveryUser(
		t, ctx, users, staleCredentialUserID, "stale-reset@example.com", baseTime,
		identity.UserStatusActive, true,
	)
	credential := createRecoveryCredential(
		t, ctx, credentials, staleCredentialID, user.ID,
		[]byte("silver-river-compass-62"), baseTime.Add(time.Second), false,
	)
	delivery, err := service.RequestPasswordReset(ctx, user.Email)
	if err != nil || delivery == nil {
		t.Fatalf("request stale-credential reset = %+v, %v", delivery, err)
	}
	replacementHash, err := identity.NewPasswordHasher().Hash(
		[]byte("external-password-change-91"),
	)
	if err != nil {
		t.Fatalf("hash intervening password: %v", err)
	}
	credential.PasswordHash = replacementHash
	credential.PasswordAlgorithm = identity.PasswordAlgorithmArgon2id
	credential.UpdatedAt = time.Now().UTC().Truncate(time.Microsecond)
	if _, err := credentials.Update(
		ctx, credential, credential.CreatedAt,
	); err != nil {
		t.Fatalf("persist intervening password change: %v", err)
	}
	if _, err := service.ResetPassword(
		ctx, delivery.Token.Encoded(), []byte("replacement-after-stale-token-54"),
	); !errors.Is(err, identity.ErrInvalidPasswordReset) {
		t.Errorf("stale-credential reset error = %v", err)
	}
	assertOneActiveRecoverySecret(t, ctx, pool, user.ID, "password_reset")
}

func assertInvitationPendingUserCannotVerify(
	t *testing.T,
	ctx context.Context,
	pool *database.Pool,
	users *identity.UserRepository,
	service *identity.RecoveryService,
	baseTime time.Time,
) {
	t.Helper()
	inviter := createRecoveryUser(
		t, ctx, users, recoveryInviterID, "recovery-inviter@example.com", baseTime,
		identity.UserStatusActive, true,
	)
	invitee := createRecoveryUser(
		t, ctx, users, recoveryInviteeID, "invitation-bound@example.com", baseTime,
		identity.UserStatusPending, false,
	)
	role, err := identity.NewAuthorizationRepository(pool).FindRoleByKey(ctx, identity.PrivilegedRoleAdministrator)
	if err != nil {
		role = identity.Role{
			ID: recoveryInviteRoleID, Key: identity.PrivilegedRoleAdministrator,
			Name: "Recovery invitation role", Description: "Integration fixture.",
			System: true, CreatedAt: baseTime, UpdatedAt: baseTime,
		}
		if role, err = identity.NewAuthorizationRepository(pool).CreateRole(ctx, role); err != nil {
			t.Fatalf("create recovery invitation role: %v", err)
		}
	}
	token, err := identity.NewOneTimeSecretGenerator().Generate()
	if err != nil {
		t.Fatalf("generate recovery invitation token: %v", err)
	}
	digest, err := token.Digest()
	if err != nil {
		t.Fatalf("digest recovery invitation token: %v", err)
	}
	secret := identity.OneTimeSecret{
		ID: recoveryInviteSecretID, UserID: invitee.ID,
		Purpose: identity.OneTimeSecretPurposeInvitation, Digest: digest,
		Status:    identity.OneTimeSecretStatusActive,
		ExpiresAt: baseTime.Add(48 * time.Hour),
		CreatedAt: baseTime, UpdatedAt: baseTime,
	}
	if _, err := identity.NewOneTimeSecretRepository(pool).Create(ctx, secret); err != nil {
		t.Fatalf("create recovery invitation secret: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		INSERT INTO auth.invitations (
		    one_time_secret_id, one_time_secret_purpose,
		    role_id, invited_by, created_at
		) VALUES ($1::uuid, 'invitation', $2::uuid, $3::uuid, $4)`,
		secret.ID, role.ID, inviter.ID, baseTime,
	); err != nil {
		t.Fatalf("create recovery invitation binding: %v", err)
	}
	delivery, err := service.RequestEmailVerification(ctx, invitee.Email)
	if err != nil || delivery != nil {
		t.Errorf("invitation-bound verification request = %+v, %v", delivery, err)
	}
}

func assertExpiredVerificationRejected(
	t *testing.T,
	ctx context.Context,
	pool *database.Pool,
	users *identity.UserRepository,
	baseTime time.Time,
) {
	t.Helper()
	user := createRecoveryUser(
		t, ctx, users, expiredVerificationUser,
		"expired-verification@example.com", baseTime,
		identity.UserStatusPending, false,
	)
	clock := &integrationAuthenticationClock{now: baseTime.Add(time.Minute)}
	config := identity.DefaultRecoveryConfig()
	config.EmailVerificationTTL = time.Minute
	service, err := identity.NewRecoveryService(
		identity.NewPostgreSQLRecoveryStore(pool),
		identity.NewPasswordHasher(),
		&integrationAuthenticationIDs{values: []string{expiredVerificationID}},
		identity.NewOneTimeSecretGenerator(),
		clock,
		config,
	)
	if err != nil {
		t.Fatalf("create expiring verification service: %v", err)
	}
	delivery, err := service.RequestEmailVerification(ctx, user.Email)
	if err != nil || delivery == nil {
		t.Fatalf("request expiring verification = %+v, %v", delivery, err)
	}
	clock.now = delivery.ExpiresAt.Add(time.Microsecond)
	if _, err := service.VerifyEmail(
		ctx, delivery.Token.Encoded(),
	); !errors.Is(err, identity.ErrInvalidEmailVerification) {
		t.Errorf("expired verification error = %v", err)
	}
}
