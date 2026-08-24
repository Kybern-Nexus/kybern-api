package integration_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/billing"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/enrollmentbilling"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/installmentbilling"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/paidenrollment"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/outbox"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

const installmentBillingLearnerID identity.UserID = "d1000000-0000-4000-8000-000000000001"

func TestInstallmentBillingAccessLifecycleAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool := testDatabase.OpenPool(t)
	base := time.Now().UTC().Add(-40 * time.Minute).Truncate(time.Microsecond)

	authorization := setupAcademyAdministrationIdentity(t, ctx, pool, base)
	users := identity.NewUserRepository(pool)
	createWorkflowUserWithStatus(t, ctx, users, installmentBillingLearnerID, "installment-lifecycle@example.com", base.Add(time.Millisecond), identity.UserStatusActive)
	cohort, course := createPublishedWorkflowCourse(t, ctx, pool, authorization, base)
	if _, err := pool.Exec(ctx, `UPDATE academy.courses SET tuition_amount_minor=25000000,installment_enabled=TRUE,installment_initial_amount_minor=10000000,installment_count=3,installment_interval_days=30,installment_grace_days=3 WHERE id=$1::uuid`, course.ID); err != nil {
		t.Fatalf("configure installment terms: %v", err)
	}

	academyClock := &mutableAcademyClock{now: cohort.ApplicationsOpenAt.Add(time.Minute)}
	academyStore := academy.NewPostgreSQLApplicationEnrollmentStore(pool)
	academyService, err := academy.NewApplicationEnrollmentService(academyStore, postgresWorkflowIdentity{users: users, authorization: authorization}, &concurrentAcademyIDs{}, academyClock)
	if err != nil {
		t.Fatalf("construct Academy application service: %v", err)
	}
	progress, err := academyService.StartOrResumeApplication(ctx, academy.StartOrResumeApplicationInput{ApplicantID: academy.UserID(installmentBillingLearnerID), CohortID: cohort.ID, CourseID: course.ID})
	if err != nil {
		t.Fatalf("start installment application: %v", err)
	}
	progress, err = academyService.SaveApplicationDraft(ctx, academy.SaveApplicationDraftInput{ActorID: academy.UserID(installmentBillingLearnerID), ApplicationID: progress.Application.ID, Profile: workflowSubmissionInput(installmentBillingLearnerID, cohort.ID, course.ID).Profile})
	if err != nil {
		t.Fatalf("save installment application: %v", err)
	}
	submission, err := academyService.SubmitApplicationForPayment(ctx, academy.ApplicationMutationInput{ActorID: academy.UserID(installmentBillingLearnerID), ApplicationID: progress.Application.ID, PaymentPlan: academy.PaymentPlanInstallments})
	if err != nil || submission.Application.PaymentPlan != academy.PaymentPlanInstallments {
		t.Fatalf("submit installment application = %+v, %v", submission, err)
	}

	initializer, err := billing.NewPostgreSQLPaymentInitializationService(pool, installmentProvider{})
	if err != nil {
		t.Fatalf("construct Billing initializer: %v", err)
	}
	initialized, err := initializer.Initialize(ctx, billing.InitializePaymentInput{
		PayerUserID: billing.UserID(installmentBillingLearnerID), SubjectID: billing.SubjectID(submission.Application.ID),
		CustomerEmail:    "installment-lifecycle@example.com",
		AmountDue:        billing.Money{MinorUnits: 25_000_000, Currency: billing.CurrencyNGN},
		CollectionAmount: billing.Money{MinorUnits: 10_000_000, Currency: billing.CurrencyNGN},
		InstallmentTerms: &billing.InstallmentPlanTerms{InitialAmount: billing.Money{MinorUnits: 10_000_000, Currency: billing.CurrencyNGN}, Count: 3, IntervalDays: 30, GraceDays: 3, CohortStartsAt: cohort.StartsAt},
	})
	if err != nil {
		t.Fatalf("initialize installment obligation: %v", err)
	}

	reconciliation, err := installmentbilling.NewHandler(pool)
	if err != nil {
		t.Fatalf("construct installment reconciliation: %v", err)
	}
	paidEnrollment, err := paidenrollment.NewPostgreSQLHandlerWithPolicy(pool, reconciliation)
	if err != nil {
		t.Fatalf("construct paid enrollment handler: %v", err)
	}
	contributionEvent := settleInstallmentFixture(t, ctx, pool, initialized.Payment.ID, 4_000_000, initialized.Checkout.UpdatedAt.Add(time.Microsecond), "d2000000-0000-4000-8000-000000000002")
	if err := reconciliation.Handle(ctx, contributionEvent); err != nil {
		t.Fatalf("reconcile sub-threshold contribution: %v", err)
	}
	if err := paidEnrollment.Handle(ctx, contributionEvent); err != nil {
		t.Fatalf("ignore sub-threshold contribution for provisioning: %v", err)
	}
	if value, err := academyStore.FindEnrollmentByApplication(ctx, submission.Application.ID); !errors.Is(err, academy.ErrEnrollmentNotFound) {
		t.Fatalf("sub-threshold enrollment = %+v, %v", value, err)
	}

	initialEvent := settleInstallmentFixture(t, ctx, pool, initialized.Payment.ID, 6_000_000, initialized.Checkout.UpdatedAt.Add(2*time.Microsecond), "d3000000-0000-4000-8000-000000000003")
	if err := reconciliation.Handle(ctx, initialEvent); err != nil {
		t.Fatalf("reconcile initial installment: %v", err)
	}
	if err := paidEnrollment.Handle(ctx, initialEvent); err != nil {
		t.Fatalf("activate initial installment enrollment: %v", err)
	}

	enrollment, err := academyStore.FindEnrollmentByApplication(ctx, submission.Application.ID)
	if err != nil || !enrollment.CanAccess() {
		t.Fatalf("active installment enrollment = %+v, %v", enrollment, err)
	}
	content, err := academy.NewCurriculumContentService(academy.NewPostgreSQLCurriculumContentStore(pool), identityAcademyAuthorizer{service: authorization}, &concurrentAcademyIDs{}, academyClock)
	if err != nil {
		t.Fatalf("construct curriculum service: %v", err)
	}
	if _, err := content.GetPublishedCourseContent(ctx, academy.UserID(installmentBillingLearnerID), course.ID); err != nil {
		t.Fatalf("initial installment learner access: %v", err)
	}

	learnerBilling, err := enrollmentbilling.NewPostgreSQLService(pool)
	if err != nil {
		t.Fatalf("construct enrollment billing reader: %v", err)
	}
	summary, err := learnerBilling.Get(ctx, academy.UserID(installmentBillingLearnerID), enrollment.ID)
	if err != nil || summary.Billing.Plan == nil || summary.Billing.Plan.Status != billing.InstallmentPlanStatusActive || len(summary.Billing.Installments) != 3 || summary.Billing.Installments[0].Status != billing.InstallmentStatusPaid || len(summary.Billing.Receipts) != 2 {
		t.Fatalf("initial billing summary = %+v, %v", summary, err)
	}
	if _, err := learnerBilling.Get(ctx, academy.UserID(workflowApplicantBID), enrollment.ID); !errors.Is(err, enrollmentbilling.ErrForbidden) {
		t.Fatalf("other learner billing read error = %v", err)
	}

	secondDue := *summary.Billing.Installments[1].DueAt
	overdueAt := secondDue.Add(time.Duration(summary.Billing.Plan.GraceDays)*24*time.Hour + time.Second)
	runtime, err := installmentbilling.NewRuntime(pool, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("construct installment runtime: %v", err)
	}
	if count, err := runtime.RunPass(ctx, overdueAt); err != nil || count != 1 {
		t.Fatalf("overdue pass count=%d, error=%v", count, err)
	}
	if count, err := runtime.RunPass(ctx, overdueAt); err != nil || count != 0 {
		t.Fatalf("idempotent overdue pass count=%d, error=%v", count, err)
	}
	locked, err := academyStore.FindEnrollment(ctx, enrollment.ID)
	if err != nil || locked.PaymentLockID == nil || locked.CanAccess() {
		t.Fatalf("payment-locked enrollment = %+v, %v", locked, err)
	}
	if _, err := content.GetPublishedCourseContent(ctx, academy.UserID(installmentBillingLearnerID), course.ID); !errors.Is(err, academy.ErrCurriculumContentForbidden) {
		t.Fatalf("payment-locked curriculum error = %v", err)
	}

	secondEvent := settleInstallmentFixture(t, ctx, pool, initialized.Payment.ID, 7_500_000, overdueAt.Add(time.Minute), "d4000000-0000-4000-8000-000000000004")
	if err := reconciliation.Handle(ctx, secondEvent); err != nil {
		t.Fatalf("reconcile overdue installment: %v", err)
	}
	if err := paidEnrollment.Handle(ctx, secondEvent); err != nil {
		t.Fatalf("ignore later installment for provisioning: %v", err)
	}
	restored, err := academyStore.FindEnrollment(ctx, enrollment.ID)
	if err != nil || restored.PaymentLockID != nil || !restored.CanAccess() {
		t.Fatalf("restored enrollment = %+v, %v", restored, err)
	}
	if _, err := content.GetPublishedCourseContent(ctx, academy.UserID(installmentBillingLearnerID), course.ID); err != nil {
		t.Fatalf("restored curriculum access: %v", err)
	}

	finalEvent := settleInstallmentFixture(t, ctx, pool, initialized.Payment.ID, 7_500_000, overdueAt.Add(2*time.Minute), "d5000000-0000-4000-8000-000000000005")
	if err := reconciliation.Handle(ctx, finalEvent); err != nil {
		t.Fatalf("reconcile final installment: %v", err)
	}
	if err := paidEnrollment.Handle(ctx, finalEvent); err != nil {
		t.Fatalf("ignore final installment for provisioning: %v", err)
	}
	summary, err = learnerBilling.Get(ctx, academy.UserID(installmentBillingLearnerID), enrollment.ID)
	if err != nil || summary.Billing.Payment.Status != billing.PaymentStatusPaid || summary.Billing.Remaining.MinorUnits != 0 || summary.Billing.Plan == nil || summary.Billing.Plan.Status != billing.InstallmentPlanStatusPaid || len(summary.Billing.Receipts) != 4 {
		t.Fatalf("completed billing summary = %+v, %v", summary, err)
	}
	var enrollments, studentRoles, lockHistory, overdueEvents int
	if err := pool.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM academy.enrollments WHERE application_id=$1::uuid),(SELECT COUNT(*) FROM auth.role_assignments assignment JOIN auth.roles role ON role.id=assignment.role_id WHERE assignment.user_id=$2::uuid AND role.role_key='academy.student'),(SELECT COUNT(*) FROM academy.enrollment_payment_locks WHERE enrollment_id=$3::uuid AND released_at IS NOT NULL),(SELECT COUNT(*) FROM shared.outbox_events WHERE event_type=$4)`, submission.Application.ID, installmentBillingLearnerID, enrollment.ID, installmentbilling.InstallmentOverdueEventType).Scan(&enrollments, &studentRoles, &lockHistory, &overdueEvents); err != nil {
		t.Fatalf("inspect installment lifecycle rows: %v", err)
	}
	if enrollments != 1 || studentRoles != 1 || lockHistory != 1 || overdueEvents != 1 {
		t.Fatalf("lifecycle rows enrollments=%d roles=%d locks=%d overdue_events=%d", enrollments, studentRoles, lockHistory, overdueEvents)
	}
}

type installmentProvider struct{}

func (installmentProvider) Initialize(_ context.Context, request billing.ProviderInitializationRequest) (billing.ProviderInitialization, error) {
	return billing.ProviderInitialization{AuthorizationURL: "https://checkout.paystack.com/" + request.Reference, AccessCode: "access_" + request.Reference, Reference: request.Reference}, nil
}

func settleInstallmentFixture(t *testing.T, ctx context.Context, pool *database.Pool, paymentID billing.PaymentID, amountMinor int64, at time.Time, idPrefix string) outbox.StoredEvent {
	t.Helper()
	summary, err := billing.NewPostgreSQLPaymentSummaryStore(pool).FindPaymentSummaryBySubject(ctx, billing.PaymentPurposeAcademyEnrollment, billing.SubjectID(paymentSubject(t, ctx, pool, paymentID)))
	if err != nil {
		t.Fatalf("read payment before settlement: %v", err)
	}
	payment := summary.Payment
	transactionID := billing.TransactionID(idPrefix)
	receiptID := billing.ReceiptID(incrementFixtureUUID(idPrefix, 1))
	allocationID := billing.AllocationID(incrementFixtureUUID(idPrefix, 2))
	transaction, err := billing.NewTransaction(transactionID, payment, billing.PaymentProviderPaystack, "TEST-"+idPrefix, billing.Money{MinorUnits: amountMinor, Currency: billing.CurrencyNGN}, at)
	if err != nil {
		t.Fatalf("create settlement transaction: %v", err)
	}
	if err := transaction.Succeed("provider-"+idPrefix, "card", transaction.Amount, billing.Money{Currency: billing.CurrencyNGN}, at); err != nil {
		t.Fatalf("settle transaction: %v", err)
	}
	allocation, err := payment.AllocateTransaction(allocationID, transaction, transaction.Amount, at)
	if err != nil {
		t.Fatalf("allocate settlement: %v", err)
	}
	receipt, err := billing.NewReceipt(receiptID, "KYN-2026-"+fmt.Sprintf("%012d", len(summary.Receipts)+1), transaction, at)
	if err != nil {
		t.Fatalf("create settlement receipt: %v", err)
	}
	event, err := billing.NewPaymentReceivedEvent(payment, transaction, receipt, allocation)
	if err != nil {
		t.Fatalf("create settlement event: %v", err)
	}
	var stored outbox.StoredEvent
	err = pool.WithinTransaction(ctx, func(tx database.Transaction) error {
		if _, execErr := tx.Exec(ctx, `INSERT INTO billing.transactions(id,payment_id,provider,provider_reference,provider_transaction_id,channel,amount_minor,fee_minor,currency,status,status_changed_at,succeeded_at,created_at,updated_at) VALUES($1::uuid,$2::uuid,$3,$4,$5,$6,$7,0,$8,$9,$10,$10,$10,$10)`, transaction.ID, transaction.PaymentID, transaction.Provider, transaction.ProviderReference, transaction.ProviderTransactionID, transaction.Channel, transaction.Amount.MinorUnits, transaction.Amount.Currency, transaction.Status, at); execErr != nil {
			return execErr
		}
		if _, execErr := tx.Exec(ctx, `INSERT INTO billing.allocations(id,payment_id,transaction_id,amount_minor,currency,allocated_at,created_at) VALUES($1::uuid,$2::uuid,$3::uuid,$4,$5,$6,$6)`, allocation.ID, allocation.PaymentID, allocation.TransactionID, allocation.Amount.MinorUnits, allocation.Amount.Currency, at); execErr != nil {
			return execErr
		}
		if _, execErr := tx.Exec(ctx, `UPDATE billing.payments SET allocated_amount_minor=$2,status=$3,status_changed_at=$4,paid_at=$5,updated_at=$4 WHERE id=$1::uuid`, payment.ID, payment.AllocatedAmount.MinorUnits, payment.Status, payment.StatusChangedAt, payment.PaidAt); execErr != nil {
			return execErr
		}
		if _, execErr := tx.Exec(ctx, `UPDATE billing.checkout_sessions SET status='invalidated',invalidated_at=$2,updated_at=$2 WHERE payment_id=$1::uuid AND status='active'`, payment.ID, at); execErr != nil {
			return execErr
		}
		if _, execErr := tx.Exec(ctx, `INSERT INTO billing.receipts(id,number,payment_id,transaction_id,amount_minor,currency,issued_at,created_at) VALUES($1::uuid,$2,$3::uuid,$4::uuid,$5,$6,$7,$7)`, receipt.ID, receipt.Number, receipt.PaymentID, receipt.TransactionID, receipt.Amount.MinorUnits, receipt.Amount.Currency, at); execErr != nil {
			return execErr
		}
		var enqueueErr error
		stored, enqueueErr = outbox.NewRepository(tx).Enqueue(ctx, event)
		return enqueueErr
	})
	if err != nil {
		t.Fatalf("persist settlement fixture: %v", err)
	}
	return stored
}

func paymentSubject(t *testing.T, ctx context.Context, pool *database.Pool, paymentID billing.PaymentID) string {
	t.Helper()
	var subject string
	if err := pool.QueryRow(ctx, `SELECT subject_id::text FROM billing.payments WHERE id=$1::uuid`, paymentID).Scan(&subject); err != nil {
		t.Fatalf("read payment subject: %v", err)
	}
	return subject
}

func incrementFixtureUUID(value string, delta byte) string {
	last := value[len(value)-1]
	return value[:len(value)-1] + string(last+delta)
}
