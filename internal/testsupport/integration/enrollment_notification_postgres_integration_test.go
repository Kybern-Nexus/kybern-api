package integration_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/enrollmentnotification"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/paidenrollment"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/notification"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
	platformworker "github.com/Kybern-Nexus/kybern-api/internal/platform/worker"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

const enrollmentNotificationCredentialID identity.CredentialID = "b9000000-0000-4000-8000-000000000009"

func TestEnrollmentNotificationWorkerAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	pool := testDatabase.OpenPool(t)
	base := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Microsecond)

	authorization := setupAcademyAdministrationIdentity(t, ctx, pool, base)
	users := identity.NewUserRepository(pool)
	createWorkflowUserWithStatus(
		t, ctx, users, paidEnrollmentApplicantID,
		"enrollment-notification@example.com", base.Add(time.Millisecond),
		identity.UserStatusActive,
	)
	applicant := verifyEnrollmentNotificationUser(t, ctx, users)
	oldPassword := []byte("enrollment-copper-harbor-91")
	newPassword := []byte("enrollment-violet-summit-83")
	defer clear(oldPassword)
	defer clear(newPassword)
	createEnrollmentNotificationCredential(t, ctx, pool, applicant, oldPassword)

	cohort, course := createPublishedWorkflowCourse(t, ctx, pool, authorization, base)
	academyClock := &mutableAcademyClock{now: cohort.ApplicationsOpenAt.Add(time.Minute)}
	academyService, err := academy.NewApplicationEnrollmentService(
		academy.NewPostgreSQLApplicationEnrollmentStore(pool),
		postgresWorkflowIdentity{users: users, authorization: authorization},
		&concurrentAcademyIDs{}, academyClock,
	)
	if err != nil {
		t.Fatalf("create Academy application service: %v", err)
	}
	submission, err := academyService.SubmitApplication(ctx, workflowSubmissionInput(
		paidEnrollmentApplicantID, cohort.ID, course.ID,
	))
	if err != nil {
		t.Fatalf("submit notification application: %v", err)
	}
	paidAt := submission.Application.UpdatedAt.Add(time.Minute)
	billingEvent := enqueuePaidEnrollmentEvent(t, ctx, pool, submission.Application, paidAt)

	sender := newRetryingNotificationSender(1)
	paidHandler, err := paidenrollment.NewPostgreSQLHandler(pool)
	if err != nil {
		t.Fatalf("create paid-enrollment handler: %v", err)
	}
	notificationHandler, err := enrollmentnotification.NewPostgreSQLHandler(pool, sender)
	if err != nil {
		t.Fatalf("create enrollment-notification handler: %v", err)
	}
	registry := platformworker.NewRegistry()
	if err := registry.Register(billing.PaymentReceivedEventType, paidHandler); err != nil {
		t.Fatalf("register paid-enrollment handler: %v", err)
	}
	if err := registry.Register(
		academy.AcademyEnrollmentActivatedEventType, notificationHandler,
	); err != nil {
		t.Fatalf("register enrollment-notification handler: %v", err)
	}
	workerConfig := platformworker.DefaultConfig("enrollment-notification-integration")
	workerConfig.PollInterval = 5 * time.Millisecond
	workerConfig.RetryBaseDelay = 5 * time.Millisecond
	workerConfig.RetryMaxDelay = 10 * time.Millisecond
	runtime, err := platformworker.NewRuntime(
		outbox.NewDeliveryRepository(pool), registry,
		slog.New(slog.NewTextHandler(io.Discard, nil)), workerConfig,
	)
	if err != nil {
		t.Fatalf("create worker runtime: %v", err)
	}
	workerCtx, stopWorker := context.WithCancel(ctx)
	workerResult := make(chan error, 1)
	go func() { workerResult <- runtime.Run(workerCtx) }()

	var delivered notification.Message
	select {
	case delivered = <-sender.delivered:
	case <-ctx.Done():
		t.Fatalf("wait for enrollment notification: %v", ctx.Err())
	}
	stopWorker()
	if err := <-workerResult; err != nil {
		t.Fatalf("enrollment notification worker stopped: %v", err)
	}

	enrollment, err := academy.NewPostgreSQLApplicationEnrollmentStore(pool).
		FindEnrollmentByApplication(ctx, submission.Application.ID)
	if err != nil {
		t.Fatalf("find activated enrollment: %v", err)
	}
	if delivered.CorrelationID == billingEvent.ID ||
		delivered.IdempotencyKey == delivered.CorrelationID ||
		delivered.Template != enrollmentnotification.EnrollmentTemplate ||
		delivered.Recipient != applicant.Email || delivered.Action == nil ||
		delivered.Action.Kind != enrollmentnotification.PasswordSetupAction ||
		delivered.Parameters["course_name"] != course.Name ||
		delivered.Parameters["cohort_name"] != cohort.Name {
		t.Fatalf("delivered enrollment message = %+v", delivered)
	}
	failedToken := sender.failedToken()
	failedKey := sender.failedIdempotencyKey()
	if failedToken == "" || failedToken == delivered.Action.Secret.Encoded() ||
		failedKey == "" || failedKey == delivered.IdempotencyKey ||
		strings.Contains(delivered.Action.Secret.String(), delivered.Action.Secret.Encoded()) {
		t.Fatal("delivery retry did not rotate or protect the setup token")
	}
	assertEnrollmentNotificationPersistence(
		t, ctx, pool, enrollment.ID, failedToken,
		delivered.Action.Secret.Encoded(), delivered.CorrelationID,
	)

	recovery, err := identity.NewPostgreSQLRecoveryService(
		pool, identity.DefaultRecoveryConfig(),
	)
	if err != nil {
		t.Fatalf("create recovery service: %v", err)
	}
	if _, err := recovery.ResetPassword(ctx, failedToken, newPassword); !errors.Is(
		err, identity.ErrInvalidPasswordReset,
	) {
		t.Fatalf("failed-delivery setup token error = %v", err)
	}
	if _, err := recovery.ResetPassword(
		ctx, delivered.Action.Secret.Encoded(), newPassword,
	); err != nil {
		t.Fatalf("complete delivered account setup: %v", err)
	}
	authentication, err := identity.NewPostgreSQLAuthenticationService(
		pool, identity.DefaultAuthenticationConfig(),
	)
	if err != nil {
		t.Fatalf("create authentication service: %v", err)
	}
	if _, err := authentication.Login(ctx, identity.LoginInput{
		Email: applicant.Email, Password: oldPassword,
	}); !errors.Is(err, identity.ErrInvalidCredentials) {
		t.Fatalf("old password login error = %v", err)
	}
	login, err := authentication.Login(ctx, identity.LoginInput{
		Email: applicant.Email, Password: newPassword,
	})
	if err != nil || login.User.ID != applicant.ID {
		t.Fatalf("new setup password login = %+v, %v", login.User, err)
	}
}

func verifyEnrollmentNotificationUser(
	t *testing.T,
	ctx context.Context,
	users *identity.UserRepository,
) identity.User {
	t.Helper()
	user, err := users.FindByID(ctx, paidEnrollmentApplicantID)
	if err != nil {
		t.Fatalf("find notification applicant: %v", err)
	}
	expectedUpdatedAt := user.UpdatedAt
	verifiedAt := expectedUpdatedAt.Add(time.Microsecond)
	user.EmailVerifiedAt = &verifiedAt
	user.UpdatedAt = verifiedAt
	updated, err := users.Update(ctx, user, expectedUpdatedAt)
	if err != nil {
		t.Fatalf("verify notification applicant email: %v", err)
	}
	return updated
}

func createEnrollmentNotificationCredential(
	t *testing.T,
	ctx context.Context,
	pool *database.Pool,
	user identity.User,
	password []byte,
) {
	t.Helper()
	hash, err := identity.NewPasswordHasher().Hash(password)
	if err != nil {
		t.Fatalf("hash notification applicant password: %v", err)
	}
	createdAt := user.UpdatedAt.Add(time.Microsecond)
	credential, err := identity.NewPasswordCredential(identity.NewPasswordCredentialParams{
		ID: enrollmentNotificationCredentialID, UserID: user.ID,
		Algorithm: identity.PasswordAlgorithmArgon2id, EncodedHash: hash.Encoded(),
		CreatedAt: createdAt,
	})
	if err != nil {
		t.Fatalf("create notification applicant credential: %v", err)
	}
	if _, err := identity.NewCredentialRepository(pool).Create(ctx, credential); err != nil {
		t.Fatalf("store notification applicant credential: %v", err)
	}
}

type retryingNotificationSender struct {
	mu                sync.Mutex
	failuresRemaining int
	failed            string
	failedKey         string
	delivered         chan notification.Message
}

func newRetryingNotificationSender(failures int) *retryingNotificationSender {
	return &retryingNotificationSender{
		failuresRemaining: failures, delivered: make(chan notification.Message, 1),
	}
}

func (*retryingNotificationSender) Ready(context.Context) error { return nil }

func (sender *retryingNotificationSender) Send(
	_ context.Context,
	message notification.Message,
) error {
	sender.mu.Lock()
	defer sender.mu.Unlock()
	if sender.failuresRemaining > 0 {
		sender.failuresRemaining--
		sender.failed = message.Action.Secret.Encoded()
		sender.failedKey = message.IdempotencyKey
		return errors.New("forced notification provider failure")
	}
	sender.delivered <- message
	return nil
}

func (sender *retryingNotificationSender) failedIdempotencyKey() string {
	sender.mu.Lock()
	defer sender.mu.Unlock()
	return sender.failedKey
}

func (sender *retryingNotificationSender) failedToken() string {
	sender.mu.Lock()
	defer sender.mu.Unlock()
	return sender.failed
}

func assertEnrollmentNotificationPersistence(
	t *testing.T,
	ctx context.Context,
	pool *database.Pool,
	enrollmentID academy.EnrollmentID,
	failedToken string,
	deliveredToken string,
	activationEventID string,
) {
	t.Helper()
	failedDigest, _ := identity.NewOneTimeSecretToken(failedToken)
	failedHash, _ := failedDigest.Digest()
	deliveredSecret, _ := identity.NewOneTimeSecretToken(deliveredToken)
	deliveredHash, _ := deliveredSecret.Digest()
	failedBytes := failedHash.Bytes()
	deliveredBytes := deliveredHash.Bytes()
	defer clear(failedBytes)
	defer clear(deliveredBytes)
	var activationStatus, failedStatus, failedReason, deliveredStatus string
	var activationAttempts, leakedTokens int
	if err := pool.QueryRow(ctx, `
		SELECT
		    event.status,
		    event.attempts,
		    (SELECT status FROM auth.one_time_secrets WHERE secret_digest = $3),
		    (SELECT revocation_reason FROM auth.one_time_secrets WHERE secret_digest = $3),
		    (SELECT status FROM auth.one_time_secrets WHERE secret_digest = $4),
		    (SELECT COUNT(*) FROM shared.outbox_events
		      WHERE payload::text LIKE '%' || $5 || '%'
		         OR payload::text LIKE '%' || $6 || '%')
		FROM shared.outbox_events AS event
		WHERE event.id = $1::uuid
		  AND event.subject = $2`,
		activationEventID, enrollmentID, failedBytes, deliveredBytes,
		failedToken, deliveredToken,
	).Scan(
		&activationStatus, &activationAttempts,
		&failedStatus, &failedReason, &deliveredStatus, &leakedTokens,
	); err != nil {
		t.Fatalf("query enrollment notification persistence: %v", err)
	}
	if activationStatus != outbox.StatusCompleted || activationAttempts != 2 ||
		failedStatus != "revoked" || failedReason != "notification_delivery_failed" ||
		deliveredStatus != "active" || leakedTokens != 0 {
		t.Fatalf(
			"notification persistence = event:%s/%d failed:%s/%s delivered:%s leaks:%d",
			activationStatus, activationAttempts, failedStatus, failedReason,
			deliveredStatus, leakedTokens,
		)
	}
}
