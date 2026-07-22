package identity_test

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

const (
	sessionTestUserID       identity.UserID       = "a1111111-1111-4111-8111-111111111111"
	sessionTestCredentialID identity.CredentialID = "a2222222-2222-4222-8222-222222222222"

	sessionFamilyOne identity.SessionFamilyID = "a3111111-1111-4311-8311-111111111111"
	sessionOne       identity.SessionID       = "a4111111-1111-4411-8411-111111111111"
	sessionOneNext   identity.SessionID       = "a4222222-2222-4422-8422-222222222222"

	concurrentFamily              identity.SessionFamilyID = "a3333333-3333-4333-8333-333333333333"
	concurrentSession             identity.SessionID       = "a4444444-4444-4444-8444-444444444444"
	concurrentReplacementA        identity.SessionID       = "a4555555-5555-4555-8555-555555555555"
	concurrentReplacementB        identity.SessionID       = "a4666666-6666-4666-8666-666666666666"
	rotationRevocationFamily      identity.SessionFamilyID = "ae111111-1111-4e11-8e11-111111111111"
	rotationRevocationSession     identity.SessionID       = "ae222222-2222-4e22-8e22-222222222222"
	rotationRevocationReplacement identity.SessionID       = "ae333333-3333-4e33-8e33-333333333333"

	revokedCurrentFamily identity.SessionFamilyID = "a3777777-7777-4777-8777-777777777777"
	revokedCurrent       identity.SessionID       = "a4777777-7777-4777-8777-777777777777"
	revokedFamily        identity.SessionFamilyID = "a3888888-8888-4888-8888-888888888888"
	revokedFamilySession identity.SessionID       = "a4888888-8888-4888-8888-888888888888"
	revokeAllFamilyA     identity.SessionFamilyID = "a3999999-9999-4999-8999-999999999999"
	revokeAllSessionA    identity.SessionID       = "a4999999-9999-4999-8999-999999999999"
	revokeAllFamilyB     identity.SessionFamilyID = "ab111111-1111-4b11-8b11-111111111111"
	revokeAllSessionB    identity.SessionID       = "ac111111-1111-4c11-8c11-111111111111"
	rolledBackFamily     identity.SessionFamilyID = "ad111111-1111-4d11-8d11-111111111111"
	transactionFamily    identity.SessionFamilyID = "af111111-1111-4f11-8f11-111111111111"
	transactionSession   identity.SessionID       = "af222222-2222-4f22-8f22-222222222222"
)

func TestDurableSessionLifecycleAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(
		t,
		integration.WithMigrations(migrations.Files),
	)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool := testDatabase.OpenPool(t)
	users := identity.NewUserRepository(pool)
	credentials := identity.NewCredentialRepository(pool)
	sessions := identity.NewSessionRepository(pool)
	baseTime := time.Now().UTC().Truncate(time.Microsecond)

	user := createIntegrationUser(
		t,
		ctx,
		users,
		sessionTestUserID,
		"sessions@example.com",
		baseTime,
	)
	credential := createIntegrationCredential(
		t,
		ctx,
		credentials,
		sessionTestCredentialID,
		user.ID,
		baseTime,
	)
	_, err := sessions.Create(ctx, sessionCreateParams(
		sessionFamilyOne,
		sessionOne,
		baseTime.Add(time.Minute),
	))
	if !errors.Is(err, identity.ErrSessionSubjectNotActive) {
		t.Fatalf("create session for pending user error = %v", err)
	}
	user = assertUserUpdates(t, ctx, users, user)
	if !user.CanAuthenticate() || !credential.IsActive() {
		t.Fatal("session subject fixture is not active")
	}
	assertTransactionScopedSessionRollback(
		t,
		ctx,
		pool,
		sessions,
		baseTime.Add(90*time.Second),
	)

	assertCreationVerificationAndRotation(
		t,
		ctx,
		pool,
		sessions,
		baseTime.Add(2*time.Minute),
	)
	assertConcurrentRotationReplay(
		t,
		ctx,
		pool,
		sessions,
		baseTime.Add(20*time.Minute),
	)
	assertConcurrentRotationAndRevocation(
		t,
		ctx,
		sessions,
		baseTime.Add(30*time.Minute),
	)
	assertSessionRevocations(
		t,
		ctx,
		sessions,
		baseTime.Add(40*time.Minute),
	)
}

func assertTransactionScopedSessionRollback(
	t *testing.T,
	ctx context.Context,
	pool *database.Pool,
	repository *identity.SessionRepository,
	createdAt time.Time,
) {
	t.Helper()
	rollback := errors.New("roll back composed login transaction")
	var created identity.CreatedSession
	err := pool.WithinTransaction(ctx, func(tx database.Transaction) error {
		var createErr error
		created, createErr = repository.CreateInTransaction(
			ctx,
			tx,
			sessionCreateParams(transactionFamily, transactionSession, createdAt),
		)
		if createErr != nil {
			return createErr
		}
		return rollback
	})
	if !errors.Is(err, rollback) {
		t.Fatalf("transaction-scoped session rollback error = %v", err)
	}
	assertSessionRejected(t, ctx, repository, created.Secret, createdAt)
	var familyCount int
	if err := pool.QueryRow(
		ctx,
		`SELECT COUNT(*) FROM auth.session_families WHERE id = $1::uuid`,
		transactionFamily,
	).Scan(&familyCount); err != nil {
		t.Fatalf("count transaction-rolled-back family: %v", err)
	}
	if familyCount != 0 {
		t.Errorf("transaction-rolled-back family count = %d, want 0", familyCount)
	}
}

func assertConcurrentRotationAndRevocation(
	t *testing.T,
	ctx context.Context,
	repository *identity.SessionRepository,
	createdAt time.Time,
) {
	t.Helper()
	created := createSessionFixture(
		t,
		ctx,
		repository,
		rotationRevocationFamily,
		rotationRevocationSession,
		createdAt,
	)
	mutatedAt := createdAt.Add(time.Minute)
	start := make(chan struct{})
	rotationResult := make(chan struct {
		created identity.CreatedSession
		err     error
	}, 1)
	revocationResult := make(chan error, 1)
	go func() {
		<-start
		rotated, err := repository.Rotate(ctx, identity.RotateSessionParams{
			CurrentSecret:        created.Secret,
			ReplacementSessionID: rotationRevocationReplacement,
			RotatedAt:            mutatedAt,
			IdleExpiresAt:        mutatedAt.Add(30 * time.Minute),
			ClientIP:             "203.0.113.10",
			UserAgent:            "Kybern rotation/revocation race test",
		})
		rotationResult <- struct {
			created identity.CreatedSession
			err     error
		}{created: rotated, err: err}
	}()
	go func() {
		<-start
		revocationResult <- repository.RevokeFamily(
			ctx,
			created.Family.ID,
			created.Session.UserID,
			mutatedAt,
			"administrative_revocation",
		)
	}()
	close(start)
	rotation := <-rotationResult
	if err := <-revocationResult; err != nil {
		t.Fatalf("concurrent RevokeFamily() error = %v", err)
	}
	if rotation.err != nil && !errors.Is(rotation.err, identity.ErrSessionNotUsable) {
		t.Fatalf("concurrent Rotate() error = %v", rotation.err)
	}
	assertSessionRejected(t, ctx, repository, created.Secret, mutatedAt)
	if rotation.err == nil {
		assertSessionRejected(t, ctx, repository, rotation.created.Secret, mutatedAt)
	}
}

func assertCreationVerificationAndRotation(
	t *testing.T,
	ctx context.Context,
	pool database.DBTX,
	repository *identity.SessionRepository,
	createdAt time.Time,
) {
	t.Helper()
	created, err := repository.Create(
		ctx,
		sessionCreateParams(sessionFamilyOne, sessionOne, createdAt),
	)
	if err != nil {
		t.Fatalf("create durable session: %v", err)
	}
	if created.Session.Status != identity.SessionStatusActive ||
		created.Family.Status != identity.SessionFamilyStatusActive {
		t.Fatalf("created session/family = %+v/%+v", created.Session, created.Family)
	}
	verified, err := repository.Verify(
		ctx,
		created.Secret,
		createdAt.Add(time.Minute),
	)
	if err != nil || verified.ID != created.Session.ID {
		t.Fatalf("verify created session = %+v, %v", verified, err)
	}
	assertOnlyDigestsWereStored(t, ctx, pool, created)
	activityAt := createdAt.Add(10 * time.Minute)
	active, err := repository.VerifyAndRecordActivity(
		ctx,
		created.Secret,
		activityAt,
		5*time.Minute,
	)
	if err != nil {
		t.Fatalf("verify and record session activity: %v", err)
	}
	if !active.LastSeenAt.Equal(activityAt) ||
		!active.IdleExpiresAt.Equal(createdAt.Add(40*time.Minute)) ||
		!active.AbsoluteExpiresAt.Equal(created.Session.AbsoluteExpiresAt) {
		t.Errorf("recorded session activity = %+v", active)
	}
	coalesced, err := repository.VerifyAndRecordActivity(
		ctx,
		created.Secret,
		activityAt.Add(time.Minute),
		5*time.Minute,
	)
	if err != nil || !coalesced.LastSeenAt.Equal(activityAt) {
		t.Errorf("coalesced session activity = %+v, %v", coalesced, err)
	}

	rotatedAt := createdAt.Add(12 * time.Minute)
	rotated, err := repository.Rotate(ctx, identity.RotateSessionParams{
		CurrentSecret:        created.Secret,
		ReplacementSessionID: sessionOneNext,
		RotatedAt:            rotatedAt,
		IdleExpiresAt:        rotatedAt.Add(30 * time.Minute),
		ClientIP:             "198.51.100.7",
		UserAgent:            "Kybern rotated session test",
	})
	if err != nil {
		t.Fatalf("rotate durable session: %v", err)
	}
	if !rotated.Session.AbsoluteExpiresAt.Equal(created.Session.AbsoluteExpiresAt) {
		t.Errorf(
			"rotation extended absolute expiry: %v -> %v",
			created.Session.AbsoluteExpiresAt,
			rotated.Session.AbsoluteExpiresAt,
		)
	}
	assertSessionRejected(t, ctx, repository, created.Secret, rotatedAt)
	verified, err = repository.Verify(ctx, rotated.Secret, rotatedAt)
	if err != nil || verified.ID != rotated.Session.ID {
		t.Fatalf("verify rotated session = %+v, %v", verified, err)
	}
	storedOld, err := repository.FindByID(ctx, created.Session.ID)
	if err != nil || storedOld.Status != identity.SessionStatusSuperseded ||
		storedOld.SupersededBySessionID == nil ||
		*storedOld.SupersededBySessionID != rotated.Session.ID {
		t.Errorf("stored superseded session = %+v, %v", storedOld, err)
	}

	_, err = repository.Create(
		ctx,
		sessionCreateParams(rolledBackFamily, sessionOneNext, createdAt.Add(13*time.Minute)),
	)
	if !errors.Is(err, identity.ErrSessionAlreadyExists) {
		t.Fatalf("duplicate session creation error = %v", err)
	}
	var familyCount int
	if err := pool.QueryRow(
		ctx,
		`SELECT COUNT(*) FROM auth.session_families WHERE id = $1::uuid`,
		rolledBackFamily,
	).Scan(&familyCount); err != nil {
		t.Fatalf("count rolled-back session family: %v", err)
	}
	if familyCount != 0 {
		t.Errorf("rolled-back family count = %d, want 0", familyCount)
	}
}

func assertConcurrentRotationReplay(
	t *testing.T,
	ctx context.Context,
	pool database.DBTX,
	repository *identity.SessionRepository,
	createdAt time.Time,
) {
	t.Helper()
	created, err := repository.Create(
		ctx,
		sessionCreateParams(concurrentFamily, concurrentSession, createdAt),
	)
	if err != nil {
		t.Fatalf("create concurrent rotation session: %v", err)
	}

	rotatedAt := createdAt.Add(time.Minute)
	replacementIDs := []identity.SessionID{
		concurrentReplacementA,
		concurrentReplacementB,
	}
	type outcome struct {
		created identity.CreatedSession
		err     error
	}
	outcomes := make(chan outcome, len(replacementIDs))
	start := make(chan struct{})
	var workers sync.WaitGroup
	for _, replacementID := range replacementIDs {
		replacementID := replacementID
		workers.Add(1)
		go func() {
			defer workers.Done()
			<-start
			rotated, rotateErr := repository.Rotate(
				ctx,
				identity.RotateSessionParams{
					CurrentSecret:        created.Secret,
					ReplacementSessionID: replacementID,
					RotatedAt:            rotatedAt,
					IdleExpiresAt:        rotatedAt.Add(30 * time.Minute),
					ClientIP:             "203.0.113.9",
					UserAgent:            "Kybern concurrent rotation test",
				},
			)
			outcomes <- outcome{created: rotated, err: rotateErr}
		}()
	}
	close(start)
	workers.Wait()
	close(outcomes)

	var successful identity.CreatedSession
	var successes int
	var replays int
	for result := range outcomes {
		switch {
		case result.err == nil:
			successes++
			successful = result.created
		case errors.Is(result.err, identity.ErrSessionReplayDetected):
			replays++
		default:
			t.Fatalf("concurrent Rotate() error = %v", result.err)
		}
	}
	if successes != 1 || replays != 1 {
		t.Fatalf("concurrent outcomes successes/replays = %d/%d", successes, replays)
	}
	assertSessionRejected(t, ctx, repository, successful.Secret, rotatedAt)

	var familyStatus string
	var familyReason *string
	if err := pool.QueryRow(
		ctx,
		`SELECT status, revocation_reason
		 FROM auth.session_families
		 WHERE id = $1::uuid`,
		concurrentFamily,
	).Scan(&familyStatus, &familyReason); err != nil {
		t.Fatalf("read replay-revoked family: %v", err)
	}
	if familyStatus != string(identity.SessionFamilyStatusRevoked) ||
		familyReason == nil ||
		*familyReason != identity.SessionRevocationReasonRefreshReplay {
		t.Errorf("replay family status/reason = %q/%v", familyStatus, familyReason)
	}
}

func assertSessionRevocations(
	t *testing.T,
	ctx context.Context,
	repository *identity.SessionRepository,
	createdAt time.Time,
) {
	t.Helper()
	current := createSessionFixture(
		t,
		ctx,
		repository,
		revokedCurrentFamily,
		revokedCurrent,
		createdAt,
	)
	revokedAt := createdAt.Add(time.Minute)
	revoked, err := repository.RevokeCurrent(
		ctx,
		current.Secret,
		revokedAt,
		"logout",
	)
	if err != nil || revoked.Status != identity.SessionStatusRevoked {
		t.Fatalf("revoke current session = %+v, %v", revoked, err)
	}
	assertSessionRejected(t, ctx, repository, current.Secret, revokedAt)

	family := createSessionFixture(
		t,
		ctx,
		repository,
		revokedFamily,
		revokedFamilySession,
		createdAt.Add(2*time.Minute),
	)
	if err := repository.RevokeFamily(
		ctx,
		family.Family.ID,
		family.Session.UserID,
		createdAt.Add(3*time.Minute),
		"privilege_changed",
	); err != nil {
		t.Fatalf("revoke session family: %v", err)
	}
	assertSessionRejected(
		t,
		ctx,
		repository,
		family.Secret,
		createdAt.Add(3*time.Minute),
	)

	allA := createSessionFixture(
		t,
		ctx,
		repository,
		revokeAllFamilyA,
		revokeAllSessionA,
		createdAt.Add(4*time.Minute),
	)
	allB := createSessionFixture(
		t,
		ctx,
		repository,
		revokeAllFamilyB,
		revokeAllSessionB,
		createdAt.Add(5*time.Minute),
	)
	revokedCount, err := repository.RevokeAllForUser(
		ctx,
		sessionTestUserID,
		createdAt.Add(6*time.Minute),
		"password_compromised",
	)
	if err != nil {
		t.Fatalf("revoke all user sessions: %v", err)
	}
	if revokedCount != 3 {
		t.Errorf("revoke-all session count = %d, want 3", revokedCount)
	}
	assertSessionRejected(t, ctx, repository, allA.Secret, createdAt.Add(6*time.Minute))
	assertSessionRejected(t, ctx, repository, allB.Secret, createdAt.Add(6*time.Minute))

	idempotentCount, err := repository.RevokeAllForUser(
		ctx,
		sessionTestUserID,
		createdAt.Add(7*time.Minute),
		"password_compromised",
	)
	if err != nil || idempotentCount != 0 {
		t.Errorf("idempotent revoke-all count/error = %d/%v", idempotentCount, err)
	}
}

func createSessionFixture(
	t *testing.T,
	ctx context.Context,
	repository *identity.SessionRepository,
	familyID identity.SessionFamilyID,
	sessionID identity.SessionID,
	createdAt time.Time,
) identity.CreatedSession {
	t.Helper()
	created, err := repository.Create(
		ctx,
		sessionCreateParams(familyID, sessionID, createdAt),
	)
	if err != nil {
		t.Fatalf("create session fixture %s: %v", sessionID, err)
	}
	return created
}

func sessionCreateParams(
	familyID identity.SessionFamilyID,
	sessionID identity.SessionID,
	createdAt time.Time,
) identity.CreateSessionParams {
	return identity.CreateSessionParams{
		FamilyID:          familyID,
		SessionID:         sessionID,
		UserID:            sessionTestUserID,
		AuthenticatedBy:   sessionTestCredentialID,
		ClientIP:          "192.0.2.44",
		UserAgent:         "Kybern PostgreSQL session test",
		CreatedAt:         createdAt,
		IdleExpiresAt:     createdAt.Add(30 * time.Minute),
		AbsoluteExpiresAt: createdAt.Add(12 * time.Hour),
	}
}

func assertSessionRejected(
	t *testing.T,
	ctx context.Context,
	repository *identity.SessionRepository,
	secret identity.SessionSecret,
	at time.Time,
) {
	t.Helper()
	_, err := repository.Verify(ctx, secret, at)
	if !errors.Is(err, identity.ErrSessionNotUsable) {
		t.Errorf("Verify() rejected-session error = %v", err)
	}
}

func assertOnlyDigestsWereStored(
	t *testing.T,
	ctx context.Context,
	pool database.DBTX,
	created identity.CreatedSession,
) {
	t.Helper()
	var storedSecret []byte
	var storedCSRF []byte
	if err := pool.QueryRow(
		ctx,
		`SELECT secret_digest, csrf_secret_digest
		 FROM auth.sessions WHERE id = $1::uuid`,
		created.Session.ID,
	).Scan(&storedSecret, &storedCSRF); err != nil {
		t.Fatalf("read stored session digests: %v", err)
	}
	wantSecret := created.Session.SecretDigest.Bytes()
	wantCSRF := created.Session.CSRFSecretDigest.Bytes()
	defer clear(wantSecret)
	defer clear(wantCSRF)
	if !bytes.Equal(storedSecret, wantSecret) || !bytes.Equal(storedCSRF, wantCSRF) {
		t.Error("database values do not match the generated secret digests")
	}
	if bytes.Contains(storedSecret, []byte(created.Secret.Encoded())) ||
		bytes.Contains(storedCSRF, []byte(created.CSRFSecret.Encoded())) {
		t.Error("database stored a raw session or CSRF secret")
	}
}
