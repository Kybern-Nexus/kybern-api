package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

const (
	workflowApplicantAID           identity.UserID        = "71000000-0000-4000-8000-000000000001"
	workflowApplicantBID           identity.UserID        = "72000000-0000-4000-8000-000000000002"
	workflowApplicantCID           identity.UserID        = "73000000-0000-4000-8000-000000000003"
	workflowIneligibleID           identity.UserID        = "74000000-0000-4000-8000-000000000004"
	workflowRetentionApplicantID   identity.UserID        = "75000000-0000-4000-8000-000000000005"
	workflowRetentionApplicantBID  identity.UserID        = "75000000-0000-4000-8000-000000000006"
	workflowRetentionApplicantCID  identity.UserID        = "75000000-0000-4000-8000-000000000007"
	workflowRetentionApplicantDID  identity.UserID        = "75000000-0000-4000-8000-000000000008"
	workflowEnrollmentPermissionID identity.PermissionID  = "76000000-0000-4000-8000-000000000006"
	workflowCohortID                                      = "77000000-0000-4000-8000-000000000007"
	workflowCourseID                                      = "78000000-0000-4000-8000-000000000008"
	workflowLeadID                                        = "79000000-0000-4000-8000-000000000009"
	workflowCurriculumID                                  = "7a000000-0000-4000-8000-00000000000a"
	workflowReviewID                                      = "7b000000-0000-4000-8000-00000000000b"
	workflowCurriculumWeekID                              = "7c000000-0000-4000-8000-00000000000c"
	workflowCurriculumMaterialID                          = "7d000000-0000-4000-8000-00000000000d"
	workflowBillingEventA          academy.BillingEventID = "8a000000-0000-4000-8000-00000000000a"
	workflowBillingEventB          academy.BillingEventID = "8b000000-0000-4000-8000-00000000000b"
)

func TestAcademySelfServicePaidEnrollmentAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool := testDatabase.OpenPool(t)
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)

	authorization := setupAcademyAdministrationIdentity(t, ctx, pool, base)
	users := identity.NewUserRepository(pool)
	createWorkflowUserWithStatus(t, ctx, users, workflowApplicantAID, "pending@example.com", base, identity.UserStatusPending)
	createWorkflowUserWithStatus(t, ctx, users, workflowApplicantBID, "active-b@example.com", base.Add(time.Millisecond), identity.UserStatusActive)
	createWorkflowUserWithStatus(t, ctx, users, workflowApplicantCID, "active-c@example.com", base.Add(2*time.Millisecond), identity.UserStatusActive)
	createWorkflowUserWithStatus(t, ctx, users, workflowIneligibleID, "suspended@example.com", base.Add(3*time.Millisecond), identity.UserStatusSuspended)
	createWorkflowUserWithStatus(t, ctx, users, workflowRetentionApplicantID, "retention@example.com", base.Add(4*time.Millisecond), identity.UserStatusActive)
	createWorkflowUserWithStatus(t, ctx, users, workflowRetentionApplicantBID, "retention-b@example.com", base.Add(5*time.Millisecond), identity.UserStatusActive)
	createWorkflowUserWithStatus(t, ctx, users, workflowRetentionApplicantCID, "retention-c@example.com", base.Add(6*time.Millisecond), identity.UserStatusActive)
	createWorkflowUserWithStatus(t, ctx, users, workflowRetentionApplicantDID, "retention-d@example.com", base.Add(7*time.Millisecond), identity.UserStatusActive)
	grantEnrollmentAdministrationPermission(t, ctx, pool, base)

	cohort, course := createPublishedWorkflowCourse(t, ctx, pool, authorization, base)
	clock := &mutableAcademyClock{now: cohort.ApplicationsOpenAt.Add(time.Minute)}
	store := academy.NewPostgreSQLApplicationEnrollmentStore(pool)
	service, err := academy.NewApplicationEnrollmentService(
		store,
		postgresWorkflowIdentity{users: users, authorization: authorization},
		&concurrentAcademyIDs{},
		clock,
	)
	if err != nil {
		t.Fatalf("NewApplicationEnrollmentService() error = %v", err)
	}
	verifyApplicationDraftRetentionAgainstPostgreSQL(t, ctx, service, store, clock, cohort, course)

	draftA, err := service.StartOrResumeApplication(ctx, academy.StartOrResumeApplicationInput{
		ApplicantID: academy.UserID(workflowApplicantAID), CohortID: cohort.ID, CourseID: course.ID,
	})
	if err != nil || draftA.Application.Status != academy.ApplicationStatusDraft ||
		draftA.NextAction != academy.ApplicationNextActionCompleteForm || len(draftA.MissingFields) != 6 {
		t.Fatalf("StartOrResumeApplication(A) = %+v, %v", draftA, err)
	}
	resumedA, err := service.StartOrResumeApplication(ctx, academy.StartOrResumeApplicationInput{
		ApplicantID: academy.UserID(workflowApplicantAID), CohortID: cohort.ID, CourseID: course.ID,
	})
	if err != nil || resumedA.Application.ID != draftA.Application.ID {
		t.Fatalf("idempotent StartOrResumeApplication(A) = %+v, %v", resumedA, err)
	}
	partialA, err := service.SaveApplicationDraft(ctx, academy.SaveApplicationDraftInput{
		ActorID: academy.UserID(workflowApplicantAID), ApplicationID: draftA.Application.ID,
		Profile: academy.ApplicationProfileInput{FirstName: "Ada", LastName: "Okafor"},
	})
	if err != nil || partialA.Profile.FirstName != "Ada" || len(partialA.MissingFields) != 4 {
		t.Fatalf("SaveApplicationDraft(A) = %+v, %v", partialA, err)
	}
	resumedA, err = service.GetApplicationProgress(ctx, academy.UserID(workflowApplicantAID), course.ID)
	if err != nil || resumedA.Profile.FirstName != "Ada" || resumedA.Application.ID != draftA.Application.ID {
		t.Fatalf("GetApplicationProgress(A) = %+v, %v", resumedA, err)
	}
	if _, err = store.FindSeatReservationByApplication(ctx, draftA.Application.ID); !errors.Is(err, academy.ErrSeatReservationNotFound) {
		t.Fatalf("draft reservation error = %v, want ErrSeatReservationNotFound", err)
	}

	applicationA := submitSameApplicationConcurrently(t, ctx, service, store, cohort, course)
	if applicationA.ID != draftA.Application.ID {
		t.Fatalf("submitted application ID = %s, want resumed draft %s", applicationA.ID, draftA.Application.ID)
	}
	paymentProgressA, err := service.GetApplicationProgress(ctx, academy.UserID(workflowApplicantAID), course.ID)
	if err != nil || paymentProgressA.NextAction != academy.ApplicationNextActionPaymentRequired || paymentProgressA.Reservation == nil {
		t.Fatalf("payment progress(A) = %+v, %v", paymentProgressA, err)
	}
	applicationB := submitWorkflowApplication(t, ctx, service, workflowApplicantBID, cohort.ID, course.ID)
	_, err = service.SubmitApplication(ctx, workflowSubmissionInput(workflowApplicantCID, cohort.ID, course.ID))
	if !errors.Is(err, academy.ErrCohortCapacityReached) {
		t.Fatalf("full cohort submission error = %v", err)
	}
	_, err = service.SubmitApplication(ctx, workflowSubmissionInput(workflowIneligibleID, cohort.ID, course.ID))
	if !errors.Is(err, academy.ErrApplicantNotEligible) {
		t.Fatalf("suspended applicant error = %v", err)
	}

	clock.now = clock.now.Add(31 * time.Minute)
	expiredA, expiredReservationA, err := service.ExpireApplication(ctx, academy.ExpireApplicationInput{ApplicationID: applicationA.ID})
	if err != nil || expiredA.Status != academy.ApplicationStatusExpired || expiredReservationA.Status != academy.SeatReservationStatusExpired {
		t.Fatalf("ExpireApplication(A) = %+v, %+v, %v", expiredA, expiredReservationA, err)
	}
	applicationA = expiredA
	expiredB, expiredReservationB, err := service.ExpireApplication(ctx, academy.ExpireApplicationInput{ApplicationID: applicationB.ID})
	if err != nil || expiredB.Status != academy.ApplicationStatusExpired || expiredReservationB.Status != academy.SeatReservationStatusExpired {
		t.Fatalf("ExpireApplication(B) = %+v, %+v, %v", expiredB, expiredReservationB, err)
	}
	applicationB = expiredB
	clock.now = clock.now.Add(time.Minute)
	applicationC := submitWorkflowApplication(t, ctx, service, workflowApplicantCID, cohort.ID, course.ID)
	applicationB, reservationB, err := service.RenewApplication(ctx, academy.ApplicationMutationInput{
		ActorID: academy.UserID(workflowApplicantBID), ApplicationID: applicationB.ID,
	})
	if err != nil || reservationB.Status != academy.SeatReservationStatusHeld {
		t.Fatalf("RenewApplication(B) = %+v, %+v, %v", applicationB, reservationB, err)
	}
	_, _, err = service.RenewApplication(ctx, academy.ApplicationMutationInput{
		ActorID: academy.UserID(workflowApplicantAID), ApplicationID: applicationA.ID,
	})
	if !errors.Is(err, academy.ErrCohortCapacityReached) {
		t.Fatalf("renew into full cohort error = %v", err)
	}

	_, err = service.WithdrawApplication(ctx, academy.ApplicationMutationInput{
		ActorID: academy.UserID(workflowApplicantAID), ApplicationID: applicationC.ID,
	})
	if !errors.Is(err, academy.ErrApplicantOwnershipRequired) {
		t.Fatalf("wrong-owner withdrawal error = %v", err)
	}
	clock.now = clock.now.Add(time.Minute)
	withdrawnC, err := service.WithdrawApplication(ctx, academy.ApplicationMutationInput{
		ActorID: academy.UserID(workflowApplicantCID), ApplicationID: applicationC.ID,
	})
	if err != nil || withdrawnC.Status != academy.ApplicationStatusWithdrawn {
		t.Fatalf("WithdrawApplication(C) = %+v, %v", withdrawnC, err)
	}

	applicationA, _, err = service.RenewApplication(ctx, academy.ApplicationMutationInput{
		ActorID: academy.UserID(workflowApplicantAID), ApplicationID: applicationA.ID,
	})
	if err != nil {
		t.Fatalf("RenewApplication(A) error = %v", err)
	}
	clock.now = clock.now.Add(time.Minute)
	paymentReceivedAt := clock.now
	confirmedB, enrollmentB, err := service.ConfirmApplicationPayment(ctx, academy.ConfirmApplicationPaymentInput{
		ApplicationID: applicationB.ID, BillingEventID: workflowBillingEventB,
		PayerUserID: applicationB.ApplicantUserID, PaidAt: paymentReceivedAt,
	})
	if err != nil || confirmedB.Status != academy.ApplicationStatusSeatConfirmed || enrollmentB.Status != academy.EnrollmentStatusPending || enrollmentB.CanAccess() {
		t.Fatalf("ConfirmApplicationPayment(B) = %+v, %+v, %v", confirmedB, enrollmentB, err)
	}
	confirmedA, enrollmentA, err := service.ConfirmApplicationPayment(ctx, academy.ConfirmApplicationPaymentInput{
		ApplicationID: applicationA.ID, BillingEventID: workflowBillingEventA,
		PayerUserID: applicationA.ApplicantUserID, PaidAt: paymentReceivedAt,
	})
	if err != nil {
		t.Fatalf("ConfirmApplicationPayment(A) error = %v", err)
	}
	replayedA, replayedEnrollmentA, err := service.ConfirmApplicationPayment(ctx, academy.ConfirmApplicationPaymentInput{
		ApplicationID: applicationA.ID, BillingEventID: workflowBillingEventA,
		PayerUserID: applicationA.ApplicantUserID, PaidAt: paymentReceivedAt,
	})
	if err != nil || replayedA.ID != confirmedA.ID || replayedEnrollmentA.ID != enrollmentA.ID {
		t.Fatalf("payment replay = %+v, %+v, %v", replayedA, replayedEnrollmentA, err)
	}
	_, _, err = service.ConfirmApplicationPayment(ctx, academy.ConfirmApplicationPaymentInput{
		ApplicationID: applicationA.ID, BillingEventID: workflowBillingEventB,
		PayerUserID: applicationA.ApplicantUserID, PaidAt: paymentReceivedAt,
	})
	if !errors.Is(err, academy.ErrApplicationEnrollmentConflict) {
		t.Fatalf("mismatched payment replay error = %v", err)
	}

	_, err = service.ReactivateEnrollment(ctx, academy.EnrollmentMutationInput{
		ActorID: academy.UserID(academyAdminUserID), EnrollmentID: enrollmentA.ID,
	})
	if !errors.Is(err, academy.ErrInvalidTransition) {
		t.Fatalf("admin first activation error = %v", err)
	}
	active := activateEnrollmentFixture(t, ctx, pool, enrollmentA, clock.now.Add(time.Minute))
	clock.now = active.UpdatedAt.Add(time.Minute)
	stale := active
	suspended, err := service.SuspendEnrollment(ctx, academy.EnrollmentMutationInput{
		ActorID: academy.UserID(academyAdminUserID), EnrollmentID: active.ID,
		Reason: "Access paused during a conduct review.",
	})
	if err != nil || suspended.Status != academy.EnrollmentStatusSuspended {
		t.Fatalf("SuspendEnrollment() = %+v, %v", suspended, err)
	}
	requireAcademyEnrollmentTransition(t, &stale, academy.EnrollmentStatusCompleted, clock.now.Add(time.Minute))
	_, err = store.UpdateEnrollment(ctx, stale, active.UpdatedAt, academy.UserID(academyAdminUserID))
	if !errors.Is(err, academy.ErrConcurrentApplicationEnrollmentUpdate) {
		t.Fatalf("stale enrollment update error = %v", err)
	}
	clock.now = suspended.UpdatedAt.Add(time.Minute)
	reactivated, err := service.ReactivateEnrollment(ctx, academy.EnrollmentMutationInput{ActorID: academy.UserID(academyAdminUserID), EnrollmentID: suspended.ID})
	if err != nil || !reactivated.CanAccess() {
		t.Fatalf("ReactivateEnrollment() = %+v, %v", reactivated, err)
	}
	clock.now = reactivated.UpdatedAt.Add(time.Minute)
	completed, err := service.CompleteEnrollment(ctx, academy.EnrollmentMutationInput{ActorID: academy.UserID(academyAdminUserID), EnrollmentID: reactivated.ID})
	if err != nil || completed.Status != academy.EnrollmentStatusCompleted || completed.CanAccess() {
		t.Fatalf("CompleteEnrollment() = %+v, %v", completed, err)
	}

	assertWorkflowPersistence(t, ctx, pool, store, course.ID, completed, enrollmentB)
	assertWorkflowEventsExcludePII(t, ctx, pool)
}

func verifyApplicationDraftRetentionAgainstPostgreSQL(
	t *testing.T,
	ctx context.Context,
	service *academy.ApplicationEnrollmentService,
	store *academy.PostgreSQLApplicationEnrollmentStore,
	clock *mutableAcademyClock,
	cohort academy.Cohort,
	course academy.Course,
) {
	t.Helper()
	draft, err := service.StartOrResumeApplication(ctx, academy.StartOrResumeApplicationInput{
		ApplicantID: academy.UserID(workflowRetentionApplicantID), CohortID: cohort.ID, CourseID: course.ID,
	})
	if err != nil {
		t.Fatalf("start retention draft: %v", err)
	}
	draft, err = service.SaveApplicationDraft(ctx, academy.SaveApplicationDraftInput{
		ActorID: academy.UserID(workflowRetentionApplicantID), ApplicationID: draft.Application.ID,
		Profile: academy.ApplicationProfileInput{FirstName: "Retained", LearningGoal: "Return later"},
	})
	if err != nil {
		t.Fatalf("save retention draft: %v", err)
	}
	abandonedAt := draft.Application.UpdatedAt.Add(time.Minute)
	count, err := store.AbandonStaleApplicationDrafts(ctx, draft.Application.UpdatedAt, abandonedAt, 100)
	if err != nil || count != 1 {
		t.Fatalf("AbandonStaleApplicationDrafts() = %d, %v", count, err)
	}
	progress, err := service.GetApplicationProgress(ctx, academy.UserID(workflowRetentionApplicantID), course.ID)
	if err != nil || progress.NextAction != academy.ApplicationNextActionRestartApplication || progress.Profile.FirstName != "Retained" {
		t.Fatalf("abandoned retention progress = %+v, %v", progress, err)
	}
	clock.now = abandonedAt.Add(time.Minute)
	restarted, err := service.RestartAbandonedApplication(ctx, academy.ApplicationMutationInput{
		ActorID: academy.UserID(workflowRetentionApplicantID), ApplicationID: draft.Application.ID,
	})
	if err != nil || restarted.Application.ID != draft.Application.ID || restarted.Profile.FirstName != "Retained" ||
		restarted.Profile.LearningGoal != "Return later" ||
		restarted.NextAction != academy.ApplicationNextActionCompleteForm {
		t.Fatalf("RestartAbandonedApplication() = %+v, %v", restarted, err)
	}
	drafts := []academy.ApplicationProgress{restarted}
	for _, applicantID := range []identity.UserID{
		workflowRetentionApplicantBID, workflowRetentionApplicantCID, workflowRetentionApplicantDID,
	} {
		started, startErr := service.StartOrResumeApplication(ctx, academy.StartOrResumeApplicationInput{
			ApplicantID: academy.UserID(applicantID), CohortID: cohort.ID, CourseID: course.ID,
		})
		if startErr != nil {
			t.Fatalf("start concurrent retention draft %s: %v", applicantID, startErr)
		}
		drafts = append(drafts, started)
	}
	cutoff := drafts[0].Application.UpdatedAt
	for _, candidate := range drafts[1:] {
		if candidate.Application.UpdatedAt.After(cutoff) {
			cutoff = candidate.Application.UpdatedAt
		}
	}
	abandonedAgainAt := cutoff.Add(time.Minute)
	if total := runRetentionWorkers(t, len(drafts), func() (int, error) {
		return store.AbandonStaleApplicationDrafts(ctx, cutoff, abandonedAgainAt, 1)
	}); total != len(drafts) {
		t.Fatalf("concurrently abandoned drafts = %d, want %d", total, len(drafts))
	}
	purgedAt := abandonedAgainAt.Add(time.Minute)
	if total := runRetentionWorkers(t, len(drafts), func() (int, error) {
		return store.PurgeAbandonedApplications(ctx, abandonedAgainAt, purgedAt, 1)
	}); total != len(drafts) {
		t.Fatalf("concurrently purged drafts = %d, want %d", total, len(drafts))
	}
	for _, purged := range drafts {
		if _, err = store.FindApplication(ctx, purged.Application.ID); !errors.Is(err, academy.ErrApplicationNotFound) {
			t.Fatalf("purged application %s error = %v", purged.Application.ID, err)
		}
		if _, err = store.FindApplicationProfile(ctx, purged.Application.ID); !errors.Is(err, academy.ErrApplicationNotFound) {
			t.Fatalf("purged profile %s error = %v", purged.Application.ID, err)
		}
	}
	clock.now = purgedAt.Add(time.Minute)
}

func runRetentionWorkers(t *testing.T, workers int, operation func() (int, error)) int {
	t.Helper()
	start := make(chan struct{})
	results := make(chan int, workers)
	errorsByWorker := make(chan error, workers)
	var wait sync.WaitGroup
	for range workers {
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			count, err := operation()
			results <- count
			errorsByWorker <- err
		}()
	}
	close(start)
	wait.Wait()
	close(results)
	close(errorsByWorker)
	total := 0
	for count := range results {
		total += count
	}
	for err := range errorsByWorker {
		if err != nil {
			t.Fatalf("retention worker error = %v", err)
		}
	}
	return total
}

func workflowSubmissionInput(applicant identity.UserID, cohortID academy.CohortID, courseID academy.CourseID) academy.SubmitApplicationInput {
	return academy.SubmitApplicationInput{
		ApplicantID: academy.UserID(applicant), CohortID: cohortID, CourseID: courseID,
		Profile: academy.ApplicationProfileInput{
			FirstName: "Ada", LastName: "Okafor", Phone: "+2348000000000",
			CurrentRole: "Support engineer", LearningGoal: "Build production cloud systems safely.",
			ExperienceLevel: "beginner", HasLaptop: workflowBoolPointer(true),
		},
	}
}

func workflowBoolPointer(value bool) *bool { return &value }

func createWorkflowUserWithStatus(t *testing.T, ctx context.Context, users *identity.UserRepository, id identity.UserID, email string, createdAt time.Time, status identity.UserStatus) {
	t.Helper()
	user, err := identity.NewUser(id, email, createdAt)
	if err != nil {
		t.Fatalf("NewUser(%s): %v", id, err)
	}
	user, err = users.Create(ctx, user)
	if err != nil {
		t.Fatalf("create workflow user %s: %v", id, err)
	}
	if status == identity.UserStatusPending {
		return
	}
	changedAt := createdAt.Add(time.Second)
	user.Status, user.StatusChangedAt, user.UpdatedAt = status, changedAt, changedAt
	if _, err = users.Update(ctx, user, createdAt); err != nil {
		t.Fatalf("set workflow user %s status: %v", id, err)
	}
}

func grantEnrollmentAdministrationPermission(t *testing.T, ctx context.Context, pool academy.AdministrationDatabase, base time.Time) {
	t.Helper()
	repository := identity.NewAuthorizationRepository(pool)
	permission := identity.Permission{
		ID: workflowEnrollmentPermissionID, Key: academy.PermissionEnrollmentAdminister,
		Name: "Administer Academy enrollments", Description: "Controls post-activation Academy access.",
		CreatedAt: base, UpdatedAt: base,
	}
	if _, err := repository.CreatePermission(ctx, permission); err != nil && !errors.Is(err, identity.ErrPermissionKeyAlreadyExists) && !errors.Is(err, identity.ErrPermissionAlreadyExists) {
		t.Fatalf("create enrollment permission: %v", err)
	}
	if _, err := repository.GrantPermission(ctx, identity.RolePermission{
		RoleID: academyAdminRoleID, PermissionID: permission.ID, GrantedAt: base.Add(2 * time.Second),
	}); err != nil && !errors.Is(err, identity.ErrRolePermissionAlreadyGranted) {
		t.Fatalf("grant enrollment permission: %v", err)
	}
}

func createPublishedWorkflowCourse(t *testing.T, ctx context.Context, pool academy.AdministrationDatabase, authorization *identity.AuthorizationService, base time.Time) (academy.Cohort, academy.Course) {
	t.Helper()
	clock := &mutableAcademyClock{now: base.Add(10 * time.Minute)}
	ids := &sequenceAcademyIDs{ids: []string{workflowCohortID, workflowCourseID, workflowLeadID, workflowCurriculumID, workflowReviewID}}
	service, err := academy.NewAdministrationService(academy.NewPostgreSQLAdministrationStore(pool), identityAcademyAuthorizer{service: authorization}, ids, clock)
	if err != nil {
		t.Fatalf("NewAdministrationService(): %v", err)
	}
	cohort, err := service.CreateCohort(ctx, academy.CreateCohortInput{
		ActorID: academy.UserID(academyAdminUserID), Code: "workflow-cohort", Name: "Workflow Cohort", Capacity: 2,
		ApplicationsOpenAt: base.Add(30 * time.Minute), ApplicationsCloseAt: base.Add(7 * 24 * time.Hour),
		StartsAt: base.Add(8 * 24 * time.Hour), EndsAt: base.Add(90 * 24 * time.Hour),
	})
	if err != nil {
		t.Fatalf("CreateCohort(): %v", err)
	}
	clock.now = clock.now.Add(time.Minute)
	course, _, err := service.CreateCourse(ctx, academy.CreateCourseInput{
		ActorID: academy.UserID(academyAdminUserID), CohortID: cohort.ID,
		LeadInstructor: academy.UserID(academyLeadUserID), Code: "devops", Name: "DevOps Engineering", TuitionAmountMinor: 25_000_000,
	})
	if err != nil {
		t.Fatalf("CreateCourse(): %v", err)
	}
	clock.now = clock.now.Add(time.Minute)
	version, err := service.CreateCurriculum(ctx, academy.CreateCurriculumInput{ActorID: academy.UserID(academyLeadUserID), CourseID: course.ID})
	if err != nil {
		t.Fatalf("CreateCurriculum(): %v", err)
	}
	contentService, err := academy.NewCurriculumContentService(
		academy.NewPostgreSQLCurriculumContentStore(pool),
		identityAcademyAuthorizer{service: authorization},
		&sequenceAcademyIDs{ids: []string{workflowCurriculumWeekID, workflowCurriculumMaterialID}},
		clock,
	)
	if err != nil {
		t.Fatalf("NewCurriculumContentService(): %v", err)
	}
	clock.now = clock.now.Add(time.Minute)
	content, err := contentService.ReplaceVersionContent(ctx, academy.ReplaceCurriculumContentInput{
		ActorID: academy.UserID(academyLeadUserID), VersionID: version.ID,
		ExpectedUpdatedAt: version.UpdatedAt,
		Weeks: []academy.CurriculumWeekDraft{{
			Title: "DevOps foundations", Materials: []academy.CurriculumMaterialDraft{{
				Kind: academy.CurriculumMaterialKindLink, Title: "Course guide",
				URL: "https://academy.kybern.example/devops-guide",
			}},
		}},
	})
	if err != nil {
		t.Fatalf("ReplaceVersionContent(): %v", err)
	}
	version = content.Version
	clock.now = clock.now.Add(time.Minute)
	version, err = service.SubmitCurriculum(ctx, academy.CurriculumMutationInput{ActorID: academy.UserID(academyLeadUserID), VersionID: version.ID})
	if err != nil {
		t.Fatalf("SubmitCurriculum(): %v", err)
	}
	clock.now = clock.now.Add(time.Minute)
	version, _, err = service.ApproveCurriculum(ctx, academy.CurriculumMutationInput{ActorID: academy.UserID(academyAdminUserID), VersionID: version.ID})
	if err != nil {
		t.Fatalf("ApproveCurriculum(): %v", err)
	}
	clock.now = clock.now.Add(time.Minute)
	course, err = service.PublishCourse(ctx, academy.CourseCurriculumInput{ActorID: academy.UserID(academyAdminUserID), CourseID: course.ID, VersionID: version.ID})
	if err != nil {
		t.Fatalf("PublishCourse(): %v", err)
	}
	clock.now = cohort.ApplicationsOpenAt
	cohort, err = service.OpenCohortApplications(ctx, academy.CohortMutationInput{ActorID: academy.UserID(academyAdminUserID), CohortID: cohort.ID})
	if err != nil {
		t.Fatalf("OpenCohortApplications(): %v", err)
	}
	// Opening the whole cohort also opens its published, priced courses.
	// Reload because that operation advances the course's concurrency timestamp.
	course, err = academy.NewPostgreSQLAdministrationStore(pool).FindCourse(ctx, course.ID)
	if err != nil || !course.ApplicationsOpen {
		t.Fatalf("reload admission-ready course: %+v, %v", course, err)
	}
	return cohort, course
}

func submitSameApplicationConcurrently(t *testing.T, ctx context.Context, service *academy.ApplicationEnrollmentService, store *academy.PostgreSQLApplicationEnrollmentStore, cohort academy.Cohort, course academy.Course) academy.Application {
	t.Helper()
	start := make(chan struct{})
	errorsByWorker := make(chan error, 2)
	var wait sync.WaitGroup
	for range 2 {
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			_, err := service.SubmitApplication(ctx, workflowSubmissionInput(workflowApplicantAID, cohort.ID, course.ID))
			errorsByWorker <- err
		}()
	}
	close(start)
	wait.Wait()
	close(errorsByWorker)
	successes := 0
	for err := range errorsByWorker {
		if err == nil {
			successes++
		} else {
			t.Fatalf("concurrent SubmitApplication(): %v", err)
		}
	}
	if successes != 2 {
		t.Fatalf("idempotent submission successes = %d, want 2", successes)
	}
	applications, err := store.ListApplicationsByApplicant(ctx, academy.UserID(workflowApplicantAID), 10)
	if err != nil || len(applications) != 1 {
		t.Fatalf("applicant A applications = %+v, %v", applications, err)
	}
	return applications[0]
}

func submitWorkflowApplication(t *testing.T, ctx context.Context, service *academy.ApplicationEnrollmentService, applicant identity.UserID, cohortID academy.CohortID, courseID academy.CourseID) academy.Application {
	t.Helper()
	submission, err := service.SubmitApplication(ctx, workflowSubmissionInput(applicant, cohortID, courseID))
	if err != nil {
		t.Fatalf("SubmitApplication(%s): %v", applicant, err)
	}
	return submission.Application
}

func activateEnrollmentFixture(t *testing.T, ctx context.Context, pool academy.AdministrationDatabase, enrollment academy.Enrollment, at time.Time) academy.Enrollment {
	t.Helper()
	if _, err := pool.Exec(ctx, `UPDATE academy.enrollments SET status = 'active', status_changed_at = $2, activated_at = $2, updated_at = $2 WHERE id = $1::uuid`, enrollment.ID, at); err != nil {
		t.Fatalf("activate enrollment fixture: %v", err)
	}
	reloaded, err := academy.NewPostgreSQLApplicationEnrollmentStore(pool).FindEnrollment(ctx, enrollment.ID)
	if err != nil || !reloaded.CanAccess() {
		t.Fatalf("activated fixture = %+v, %v", reloaded, err)
	}
	return reloaded
}

func requireAcademyEnrollmentTransition(t *testing.T, enrollment *academy.Enrollment, next academy.EnrollmentStatus, at time.Time) {
	t.Helper()
	var err error
	if next == academy.EnrollmentStatusCompleted {
		err = enrollment.Complete(at)
	}
	if err != nil {
		t.Fatalf("prepare enrollment transition: %v", err)
	}
}

func assertWorkflowPersistence(t *testing.T, ctx context.Context, pool academy.AdministrationDatabase, store *academy.PostgreSQLApplicationEnrollmentStore, courseID academy.CourseID, completed academy.Enrollment, second academy.Enrollment) {
	t.Helper()
	retentionNow := time.Now().UTC().Add(100 * 365 * 24 * time.Hour)
	if count, err := store.AbandonStaleApplicationDrafts(ctx, retentionNow.Add(-time.Hour), retentionNow, 100); err != nil || count != 0 {
		t.Fatalf("retention selected non-draft applications = %d, %v", count, err)
	}
	if count, err := store.PurgeAbandonedApplications(ctx, retentionNow.Add(-time.Hour), retentionNow, 100); err != nil || count != 0 {
		t.Fatalf("purge selected payment/enrollment applications = %d, %v", count, err)
	}
	applications, err := store.ListApplicationsByCourse(ctx, courseID, 100)
	if err != nil || len(applications) != 3 {
		t.Fatalf("course applications = %d, %v", len(applications), err)
	}
	var profiles int
	if err = pool.QueryRow(ctx, `SELECT COUNT(*) FROM academy.application_profiles`).Scan(&profiles); err != nil || profiles != 3 {
		t.Fatalf("application profiles = %d, %v", profiles, err)
	}
	var held, confirmed, expired, released int
	if err = pool.QueryRow(ctx, `SELECT COUNT(*) FILTER (WHERE status='held'), COUNT(*) FILTER (WHERE status='confirmed'), COUNT(*) FILTER (WHERE status='expired'), COUNT(*) FILTER (WHERE status='released') FROM academy.seat_reservations`).Scan(&held, &confirmed, &expired, &released); err != nil {
		t.Fatalf("reservation counts: %v", err)
	}
	if held != 0 || confirmed != 2 || expired != 2 || released != 1 {
		t.Fatalf("reservation held/confirmed/expired/released = %d/%d/%d/%d", held, confirmed, expired, released)
	}
	enrollments, err := store.ListEnrollmentsByCourse(ctx, courseID, 100)
	if err != nil || len(enrollments) != 2 {
		t.Fatalf("course enrollments = %+v, %v", enrollments, err)
	}
	if completed.Status != academy.EnrollmentStatusCompleted || second.Status != academy.EnrollmentStatusPending {
		t.Fatalf("final enrollment states = %s/%s", completed.Status, second.Status)
	}
}

func assertWorkflowEventsExcludePII(t *testing.T, ctx context.Context, pool academy.AdministrationDatabase) {
	t.Helper()
	rows, err := pool.Query(ctx, `SELECT event_type, payload FROM shared.outbox_events WHERE event_type LIKE 'academy.application.%' OR event_type LIKE 'academy.seat_reservation.%' OR event_type LIKE 'academy.enrollment.%' ORDER BY occurred_at, id`)
	if err != nil {
		t.Fatalf("query workflow events: %v", err)
	}
	defer rows.Close()
	counts := make(map[string]int)
	for rows.Next() {
		var eventType string
		var payload []byte
		if err := rows.Scan(&eventType, &payload); err != nil {
			t.Fatalf("scan workflow event: %v", err)
		}
		counts[eventType]++
		encoded := string(payload)
		for _, forbidden := range []string{"@", "+2348000000000", "Ada", "Okafor", "production cloud systems"} {
			if strings.Contains(encoded, forbidden) {
				t.Errorf("event %q contains applicant data: %s", eventType, payload)
			}
		}
		var decoded map[string]any
		if err := json.Unmarshal(payload, &decoded); err != nil {
			t.Fatalf("decode workflow event: %v", err)
		}
		if decoded["operation"] == nil || decoded["status"] == nil {
			t.Errorf("event %q missing bounded metadata: %#v", eventType, decoded)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate workflow events: %v", err)
	}
	for _, eventType := range []string{
		academy.AcademyApplicationStartedEventType, academy.AcademyApplicationSubmittedEventType,
		academy.AcademyApplicationStatusChangedEventType, academy.AcademyApplicationPurgedEventType,
		academy.AcademySeatReservationHeldEventType, academy.AcademySeatReservationStatusChangedEventType,
		academy.AcademyEnrollmentCreatedEventType, academy.AcademyEnrollmentStatusChangedEventType,
	} {
		if counts[eventType] == 0 {
			t.Errorf("missing workflow event %q", eventType)
		}
	}
}

type postgresWorkflowIdentity struct {
	users         *identity.UserRepository
	authorization *identity.AuthorizationService
}

func (adapter postgresWorkflowIdentity) IsEligibleApplicant(ctx context.Context, userID academy.UserID) (bool, error) {
	user, err := adapter.users.FindByID(ctx, identity.UserID(userID))
	if errors.Is(err, identity.ErrUserNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return user.Status == identity.UserStatusPending || user.Status == identity.UserStatusActive, nil
}
func (adapter postgresWorkflowIdentity) HasPermission(ctx context.Context, userID academy.UserID, permission string) (bool, error) {
	return adapter.authorization.HasPermission(ctx, identity.UserID(userID), permission)
}

type concurrentAcademyIDs struct {
	mu   sync.Mutex
	next uint64
}

func (generator *concurrentAcademyIDs) NewID() (string, error) {
	generator.mu.Lock()
	defer generator.mu.Unlock()
	generator.next++
	return fmt.Sprintf("88000000-0000-4000-8000-%012x", generator.next), nil
}
