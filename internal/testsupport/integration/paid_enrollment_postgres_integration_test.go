package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/paidenrollment"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
	platformworker "github.com/Kybern-Nexus/kybern-api/internal/platform/worker"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

const (
	paidEnrollmentApplicantID     identity.UserID = "a1000000-0000-4000-8000-000000000001"
	paidEnrollmentPendingUserID   identity.UserID = "a1100000-0000-4000-8000-000000000011"
	paidEnrollmentPaymentID                       = "a3000000-0000-4000-8000-000000000003"
	paidEnrollmentTransactionID                   = "a4000000-0000-4000-8000-000000000004"
	paidEnrollmentReceiptID                       = "a5000000-0000-4000-8000-000000000005"
	paidEnrollmentAllocationID                    = "a6000000-0000-4000-8000-000000000006"
	paidEnrollmentEventID                         = "a7000000-0000-4000-8000-000000000007"
	paidEnrollmentRejectedEventID                 = "a8000000-0000-4000-8000-000000000008"
)

func TestPaidEnrollmentWorkerAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool := testDatabase.OpenPool(t)
	base := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Microsecond)

	authorization := setupAcademyAdministrationIdentity(t, ctx, pool, base)
	users := identity.NewUserRepository(pool)
	createWorkflowUserWithStatus(
		t, ctx, users, paidEnrollmentApplicantID,
		"paid-enrollment@example.com", base.Add(time.Millisecond), identity.UserStatusActive,
	)
	createWorkflowUserWithStatus(
		t, ctx, users, paidEnrollmentPendingUserID,
		"pending-paid-enrollment@example.com", base.Add(2*time.Millisecond), identity.UserStatusPending,
	)
	assertInactiveStudentProvisioningRejected(t, ctx, pool)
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
		t.Fatalf("submit paid application: %v", err)
	}
	academyClock.now = submission.Reservation.ExpiresAt.Add(time.Second)
	application, _, err := academyService.ExpireApplication(ctx, academy.ExpireApplicationInput{
		ApplicationID: submission.Application.ID,
	})
	if err != nil {
		t.Fatalf("expire first checkout window: %v", err)
	}
	academyClock.now = academyClock.now.Add(time.Minute)
	application, reservation, err := academyService.RenewApplication(ctx, academy.ApplicationMutationInput{
		ActorID: academy.UserID(paidEnrollmentApplicantID), ApplicationID: application.ID,
	})
	if err != nil {
		t.Fatalf("renew paid application: %v", err)
	}
	paidAt := application.UpdatedAt.Add(time.Minute)
	if !paidAt.Before(reservation.ExpiresAt) {
		t.Fatalf("test payment time %s must precede reservation expiry %s", paidAt, reservation.ExpiresAt)
	}
	event := enqueuePaidEnrollmentEvent(t, ctx, pool, application, paidAt)
	handler, err := paidenrollment.NewPostgreSQLHandler(pool)
	if err != nil {
		t.Fatalf("create paid enrollment handler: %v", err)
	}

	dropActivationFailure := installActivationFailureTrigger(t, ctx, pool)
	if err := handler.Handle(ctx, event); err == nil {
		t.Fatal("activation outbox failure unexpectedly succeeded")
	}
	store := academy.NewPostgreSQLApplicationEnrollmentStore(pool)
	enrollment, err := store.FindEnrollmentByApplication(ctx, application.ID)
	if err != nil || enrollment.Status != academy.EnrollmentStatusPending {
		t.Fatalf("pending enrollment after activation rollback = %+v, %v", enrollment, err)
	}
	assertPaidEnrollmentCounts(t, ctx, pool, application.ID, 1, 1, 0, "pending")

	dropActivationFailure()
	registry := platformworker.NewRegistry()
	if err := registry.Register(billing.PaymentReceivedEventType, handler); err != nil {
		t.Fatalf("register paid enrollment handler: %v", err)
	}
	workerConfig := platformworker.DefaultConfig("paid-enrollment-integration")
	workerConfig.PollInterval = 5 * time.Millisecond
	workerConfig.RetryBaseDelay = 5 * time.Millisecond
	workerConfig.RetryMaxDelay = 10 * time.Millisecond
	runtime, err := platformworker.NewRuntime(
		outbox.NewDeliveryRepository(pool), registry,
		slog.New(slog.NewTextHandler(io.Discard, nil)), workerConfig,
	)
	if err != nil {
		t.Fatalf("create outbox runtime: %v", err)
	}
	workerCtx, stopWorker := context.WithCancel(ctx)
	workerResult := make(chan error, 1)
	go func() { workerResult <- runtime.Run(workerCtx) }()
	waitForPaidEnrollmentCompletion(t, ctx, pool, application.ID)
	stopWorker()
	if err := <-workerResult; err != nil {
		t.Fatalf("paid enrollment worker stopped: %v", err)
	}
	if err := handler.Handle(ctx, event); err != nil {
		t.Fatalf("completed payment replay: %v", err)
	}
	assertPaidEnrollmentCounts(t, ctx, pool, application.ID, 1, 1, 1, "active")
	assertPaidEnrollmentEventLineage(t, ctx, pool, event.ID)

	progress, err := academyService.GetApplicationProgress(
		ctx, academy.UserID(paidEnrollmentApplicantID), course.ID,
	)
	if err != nil || progress.NextAction != academy.ApplicationNextActionEnrolled ||
		progress.Enrollment == nil || !progress.Enrollment.CanAccess() {
		t.Fatalf("paid application progress = %+v, %v", progress, err)
	}
}

func assertInactiveStudentProvisioningRejected(
	t *testing.T,
	ctx context.Context,
	pool *database.Pool,
) {
	t.Helper()
	service, err := identity.NewPostgreSQLStudentProvisioningService(pool)
	if err != nil {
		t.Fatalf("create student provisioning service: %v", err)
	}
	_, err = service.ProvisionStudent(ctx, identity.ProvisionStudentInput{
		UserID: paidEnrollmentPendingUserID, CausationID: paidEnrollmentRejectedEventID,
	})
	if !errors.Is(err, identity.ErrStudentSubjectNotActive) {
		t.Fatalf("pending student provisioning error = %v", err)
	}
	var assignments, events int
	if err := pool.QueryRow(ctx, `
		SELECT
		    (SELECT COUNT(*) FROM auth.role_assignments WHERE user_id = $1::uuid),
		    (SELECT COUNT(*) FROM shared.outbox_events WHERE causation_id = $2::uuid)`,
		paidEnrollmentPendingUserID, paidEnrollmentRejectedEventID,
	).Scan(&assignments, &events); err != nil {
		t.Fatalf("query rejected student provisioning: %v", err)
	}
	if assignments != 0 || events != 0 {
		t.Fatalf("rejected student provisioning assignments/events = %d/%d", assignments, events)
	}
}

func enqueuePaidEnrollmentEvent(
	t *testing.T,
	ctx context.Context,
	pool *database.Pool,
	application academy.Application,
	paidAt time.Time,
) outbox.StoredEvent {
	t.Helper()
	payload, err := json.Marshal(billing.PaymentReceivedEventPayload{
		PaymentID: paidEnrollmentPaymentID, TransactionID: paidEnrollmentTransactionID,
		ReceiptID: paidEnrollmentReceiptID, AllocationID: paidEnrollmentAllocationID,
		PayerUserID:         billing.UserID(application.ApplicantUserID),
		Purpose:             billing.PaymentPurposeAcademyEnrollment,
		SubjectID:           billing.SubjectID(application.ID),
		AmountReceivedMinor: 25_000_000, AmountDueMinor: 25_000_000,
		AllocatedMinor: 25_000_000, Currency: billing.CurrencyNGN,
		PaymentStatus: billing.PaymentStatusPaid, ReceivedAt: paidAt,
	})
	if err != nil {
		t.Fatalf("encode Billing event: %v", err)
	}
	var stored outbox.StoredEvent
	err = pool.WithinTransaction(ctx, func(tx database.Transaction) error {
		var enqueueErr error
		stored, enqueueErr = outbox.NewRepository(tx).Enqueue(ctx, outbox.Event{
			Type: billing.PaymentReceivedEventType, Version: 1,
			Source: "kybern-api/billing", Subject: paidEnrollmentPaymentID,
			Payload: payload, OccurredAt: paidAt,
		})
		return enqueueErr
	})
	if err != nil {
		t.Fatalf("enqueue Billing event: %v", err)
	}
	if _, err := pool.Exec(ctx, `
		UPDATE shared.outbox_events SET id = $2::uuid WHERE id = $1::uuid`,
		stored.ID, paidEnrollmentEventID,
	); err != nil {
		t.Fatalf("stabilize Billing event ID: %v", err)
	}
	stored.ID = paidEnrollmentEventID
	return stored
}

func installActivationFailureTrigger(
	t *testing.T,
	ctx context.Context,
	pool *database.Pool,
) func() {
	t.Helper()
	drop := func() {
		_, _ = pool.Exec(ctx, `DROP TRIGGER IF EXISTS reject_enrollment_activation_event ON shared.outbox_events`)
		_, _ = pool.Exec(ctx, `DROP FUNCTION IF EXISTS shared.reject_enrollment_activation_event()`)
	}
	t.Cleanup(drop)
	if _, err := pool.Exec(ctx, `
		CREATE FUNCTION shared.reject_enrollment_activation_event() RETURNS trigger
		LANGUAGE plpgsql AS $function$
		BEGIN
		    IF NEW.event_type = 'academy.enrollment.activated.v1' THEN
		        RAISE EXCEPTION USING ERRCODE = '23514',
		            CONSTRAINT = 'reject_enrollment_activation_event';
		    END IF;
		    RETURN NEW;
		END
		$function$;
		CREATE TRIGGER reject_enrollment_activation_event
		BEFORE INSERT ON shared.outbox_events
		FOR EACH ROW EXECUTE FUNCTION shared.reject_enrollment_activation_event()`); err != nil {
		t.Fatalf("install activation failure trigger: %v", err)
	}
	return drop
}

func waitForPaidEnrollmentCompletion(
	t *testing.T,
	ctx context.Context,
	pool *database.Pool,
	applicationID academy.ApplicationID,
) {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		var eventStatus, enrollmentStatus string
		err := pool.QueryRow(ctx, `
			SELECT event.status, enrollment.status
			FROM shared.outbox_events AS event
			JOIN academy.enrollments AS enrollment ON enrollment.application_id = $2::uuid
			WHERE event.id = $1::uuid`, paidEnrollmentEventID, applicationID,
		).Scan(&eventStatus, &enrollmentStatus)
		if err == nil && eventStatus == outbox.StatusCompleted && enrollmentStatus == "active" {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("wait for paid enrollment completion: %v (last states %s/%s, query error %v)", ctx.Err(), eventStatus, enrollmentStatus, err)
		case <-ticker.C:
		}
	}
}

func assertPaidEnrollmentCounts(
	t *testing.T,
	ctx context.Context,
	pool *database.Pool,
	applicationID academy.ApplicationID,
	wantEnrollments, wantStudentRoles, wantActivationEvents int,
	wantEnrollmentStatus string,
) {
	t.Helper()
	var enrollments, studentRoles, createdEvents, activationEvents int
	var enrollmentStatus string
	if err := pool.QueryRow(ctx, `
		SELECT
		    (SELECT COUNT(*) FROM academy.enrollments WHERE application_id = $1::uuid),
		    (SELECT COUNT(*) FROM auth.role_assignments AS assignment
		       JOIN auth.roles AS role ON role.id = assignment.role_id
		     WHERE assignment.user_id = $2::uuid AND role.role_key = 'academy.student'
		       AND assignment.revoked_at IS NULL),
		    (SELECT COUNT(*) FROM shared.outbox_events WHERE event_type = 'academy.enrollment.created.v1'
		       AND payload->>'applicationId' = $1::text),
		    (SELECT COUNT(*) FROM shared.outbox_events WHERE event_type = 'academy.enrollment.activated.v1'
		       AND payload->>'applicationId' = $1::text),
		    COALESCE((SELECT status FROM academy.enrollments WHERE application_id = $1::uuid), '')`,
		applicationID, paidEnrollmentApplicantID,
	).Scan(&enrollments, &studentRoles, &createdEvents, &activationEvents, &enrollmentStatus); err != nil {
		t.Fatalf("query paid enrollment counts: %v", err)
	}
	if enrollments != wantEnrollments || studentRoles != wantStudentRoles || createdEvents != wantEnrollments ||
		activationEvents != wantActivationEvents || enrollmentStatus != wantEnrollmentStatus {
		t.Fatalf("paid enrollment counts/status = enrollments:%d roles:%d created:%d activated:%d status:%s",
			enrollments, studentRoles, createdEvents, activationEvents, enrollmentStatus)
	}
}

func assertPaidEnrollmentEventLineage(
	t *testing.T,
	ctx context.Context,
	pool *database.Pool,
	billingEventID string,
) {
	t.Helper()
	var roleEvents, activationEvents, billingAttempts int
	var billingStatus string
	if err := pool.QueryRow(ctx, `
		SELECT
		    (SELECT COUNT(*) FROM shared.outbox_events
		     WHERE event_type = 'identity.user.role_changed.v1' AND causation_id = $1::uuid),
		    (SELECT COUNT(*) FROM shared.outbox_events
		     WHERE event_type = 'academy.enrollment.activated.v1'
		       AND payload->>'billingEventId' = $1::text),
		    status, attempts
		FROM shared.outbox_events WHERE id = $1::uuid`, billingEventID,
	).Scan(&roleEvents, &activationEvents, &billingStatus, &billingAttempts); err != nil {
		t.Fatalf("query paid enrollment event lineage: %v", err)
	}
	if roleEvents != 1 || activationEvents != 1 || billingStatus != outbox.StatusCompleted || billingAttempts != 1 {
		t.Fatalf("paid enrollment lineage/status = role:%d activation:%d status:%s attempts:%d",
			roleEvents, activationEvents, billingStatus, billingAttempts)
	}
	var privateValues int
	if err := pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM shared.outbox_events
		WHERE payload::text LIKE '%paid-enrollment@example.com%'`,
	).Scan(&privateValues); err != nil {
		t.Fatalf("query private event values: %v", err)
	}
	if privateValues != 0 {
		t.Fatalf("outbox events containing applicant email = %d", privateValues)
	}
}
