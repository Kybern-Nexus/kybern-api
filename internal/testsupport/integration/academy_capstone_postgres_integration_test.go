package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

const (
	capstoneLearnerUserID identity.UserID        = "c1000000-0000-4000-8000-000000000001"
	capstoneBillingEvent  academy.BillingEventID = "c2000000-0000-4000-8000-000000000002"
	capstonePermissionID  identity.PermissionID  = "00000000-0000-4000-8000-000000000024"
)

func TestAcademyCapstoneGraduationAndAlumniAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool := testDatabase.OpenPool(t)
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	authorization := setupAcademyAdministrationIdentity(t, ctx, pool, base)
	if _, err := identity.NewAuthorizationRepository(pool).GrantPermission(ctx, identity.RolePermission{RoleID: academyAdminRoleID, PermissionID: capstonePermissionID, GrantedAt: base.Add(3 * time.Second)}); err != nil && !errors.Is(err, identity.ErrRolePermissionAlreadyGranted) {
		t.Fatalf("grant graduation permission: %v", err)
	}
	users := identity.NewUserRepository(pool)
	createWorkflowUserWithStatus(t, ctx, users, capstoneLearnerUserID, "capstone-learner@example.com", base.Add(time.Millisecond), identity.UserStatusActive)
	cohort, course := createPublishedWorkflowCourse(t, ctx, pool, authorization, base)
	applicationClock := &mutableAcademyClock{now: cohort.ApplicationsOpenAt.Add(time.Minute)}
	applications, err := academy.NewApplicationEnrollmentService(academy.NewPostgreSQLApplicationEnrollmentStore(pool), postgresWorkflowIdentity{users: users, authorization: authorization}, &concurrentAcademyIDs{}, applicationClock)
	if err != nil {
		t.Fatal(err)
	}
	submission, err := applications.SubmitApplication(ctx, workflowSubmissionInput(capstoneLearnerUserID, cohort.ID, course.ID))
	if err != nil {
		t.Fatalf("submit application: %v", err)
	}
	applicationClock.Advance(time.Minute)
	_, pending, err := applications.ConfirmApplicationPayment(ctx, academy.ConfirmApplicationPaymentInput{ApplicationID: submission.Application.ID, BillingEventID: capstoneBillingEvent, PayerUserID: academy.UserID(capstoneLearnerUserID), PaidAt: applicationClock.now})
	if err != nil {
		t.Fatalf("confirm payment: %v", err)
	}
	active := activateEnrollmentFixture(t, ctx, pool, pending, applicationClock.now.Add(time.Minute))

	certificates := academy.NewCertificateService(academy.NewPostgreSQLCapstoneStore(pool))
	if _, err := certificates.Mine(ctx, academy.UserID(capstoneLearnerUserID), active.ID); !errors.Is(err, academy.ErrCapstoneNotFound) {
		t.Fatalf("unapproved certificate error = %v", err)
	}
	clock := &mutableAcademyClock{now: active.UpdatedAt.Add(time.Minute)}
	service, err := academy.NewCapstoneService(academy.NewPostgreSQLCapstoneStore(pool), identityAcademyAuthorizer{service: authorization}, &concurrentAcademyIDs{}, clock)
	if err != nil {
		t.Fatal(err)
	}
	draft := academy.CapstoneDraft{Title: "Production-ready learning platform", Description: "A secure multi-tenant delivery platform with observable operations.", ArchitectureDiagramURL: "https://assets.example.test/architecture.png", LiveDemoURL: "https://demo.example.test", RepositoryURL: "https://github.com/example/capstone", LinkedInURL: "https://linkedin.com/in/example", GitHubURL: "https://github.com/example"}
	created, err := service.Save(ctx, academy.SaveCapstoneInput{ActorID: academy.UserID(capstoneLearnerUserID), EnrollmentID: active.ID, Draft: draft})
	if err != nil || created.Status != academy.CapstoneStatusDraft {
		t.Fatalf("save draft: %+v %v", created, err)
	}
	resumed, err := service.Mine(ctx, academy.UserID(capstoneLearnerUserID), active.ID)
	if err != nil || resumed.ID != created.ID {
		t.Fatalf("resume capstone: %+v %v", resumed, err)
	}
	if _, err := service.Save(ctx, academy.SaveCapstoneInput{ActorID: academy.UserID(capstoneLearnerUserID), EnrollmentID: active.ID, Draft: draft}); !errors.Is(err, academy.ErrConcurrentCapstoneUpdate) {
		t.Fatalf("stale update error = %v", err)
	}

	first, err := service.Submit(ctx, academy.SubmitCapstoneInput{ActorID: academy.UserID(capstoneLearnerUserID), EnrollmentID: active.ID, ExpectedUpdatedAt: created.UpdatedAt})
	if err != nil || first.RevisionCount != 1 || first.Status != academy.CapstoneStatusSubmitted {
		t.Fatalf("first submit: %+v %v", first, err)
	}
	changed, err := service.RequestChanges(ctx, academy.ReviewCapstoneInput{ActorID: academy.UserID(academyAdminUserID), CapstoneID: first.ID, ExpectedUpdatedAt: first.UpdatedAt, Feedback: "Add an explicit recovery runbook and threat model."})
	if err != nil || changed.Status != academy.CapstoneStatusChangesRequested {
		t.Fatalf("request changes: %+v %v", changed, err)
	}
	draft.Description = "A secure multi-tenant delivery platform with observable operations, recovery runbooks, and a threat model."
	updated, err := service.Save(ctx, academy.SaveCapstoneInput{ActorID: academy.UserID(capstoneLearnerUserID), EnrollmentID: active.ID, ExpectedUpdatedAt: changed.UpdatedAt, Draft: draft})
	if err != nil {
		t.Fatalf("save revised draft: %v", err)
	}
	second, err := service.Submit(ctx, academy.SubmitCapstoneInput{ActorID: academy.UserID(capstoneLearnerUserID), EnrollmentID: active.ID, ExpectedUpdatedAt: updated.UpdatedAt})
	if err != nil || second.RevisionCount != 2 {
		t.Fatalf("second submit: %+v %v", second, err)
	}
	lockID := "c3000000-0000-4000-8000-000000000003"
	lockAt := second.UpdatedAt.Add(time.Microsecond)
	if err := pool.WithinTransaction(ctx, func(tx database.Transaction) error {
		if _, err := tx.Exec(ctx, `INSERT INTO academy.enrollment_payment_locks (id,enrollment_id,installment_id,locked_at,created_at,updated_at) VALUES ($1::uuid,$2::uuid,$3::uuid,$4,$4,$4)`, lockID, active.ID, "c4000000-0000-4000-8000-000000000004", lockAt); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE academy.enrollments SET payment_lock_id=$2::uuid WHERE id=$1::uuid`, active.ID, lockID)
		return err
	}); err != nil {
		t.Fatalf("create payment lock: %v", err)
	}
	if _, err := service.Approve(ctx, academy.ReviewCapstoneInput{ActorID: academy.UserID(academyAdminUserID), CapstoneID: second.ID, ExpectedUpdatedAt: second.UpdatedAt, Feedback: "Verified."}); !errors.Is(err, academy.ErrCapstoneConflict) {
		t.Fatalf("payment-locked graduation error = %v", err)
	}
	if err := pool.WithinTransaction(ctx, func(tx database.Transaction) error {
		if _, err := tx.Exec(ctx, `UPDATE academy.enrollment_payment_locks SET released_at=$2,released_by_event_id=$3::uuid,updated_at=$2 WHERE id=$1::uuid`, lockID, lockAt.Add(time.Microsecond), "c5000000-0000-4000-8000-000000000005"); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE academy.enrollments SET payment_lock_id=NULL WHERE id=$1::uuid`, active.ID)
		return err
	}); err != nil {
		t.Fatalf("release payment lock: %v", err)
	}
	result, err := service.Approve(ctx, academy.ReviewCapstoneInput{ActorID: academy.UserID(academyAdminUserID), CapstoneID: second.ID, ExpectedUpdatedAt: second.UpdatedAt, Feedback: "Verified against the graduation criteria."})
	if err != nil || result.Capstone.Status != academy.CapstoneStatusApproved || result.Alumni.Status != academy.AlumniProfilePublished {
		t.Fatalf("approve graduation: %+v %v", result, err)
	}
	certificate, err := certificates.Mine(ctx, academy.UserID(capstoneLearnerUserID), active.ID)
	if err != nil || certificate.ID != string(result.Graduation.ID) || certificate.GraduateName != result.Alumni.DisplayName || certificate.CourseName != result.Alumni.CourseName || !certificate.AwardedAt.Equal(result.Graduation.ApprovedAt) {
		t.Fatalf("certificate snapshot = %+v err=%v", certificate, err)
	}
	if _, err := certificates.Mine(ctx, academy.UserID(academyAdminUserID), active.ID); !errors.Is(err, academy.ErrCapstoneNotFound) {
		t.Fatalf("other learner certificate error = %v", err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO auth.account_profiles (user_id,first_name,last_name,display_name,version,updated_at) VALUES ($1::uuid,'Changed','Name','Changed',1,$2)`, capstoneLearnerUserID, base); err != nil {
		t.Fatal(err)
	}
	verified, err := certificates.Verify(ctx, certificate.ID)
	if err != nil || verified != certificate {
		t.Fatalf("profile edit changed certificate: %+v %v", verified, err)
	}
	payload, _ := json.Marshal(verified)
	var fields map[string]any
	if err := json.Unmarshal(payload, &fields); err != nil || len(fields) != 4 {
		t.Fatalf("verification fields: %s %v", payload, err)
	}
	completed, err := academy.NewPostgreSQLApplicationEnrollmentStore(pool).FindEnrollment(ctx, active.ID)
	if err != nil || completed.Status != academy.EnrollmentStatusCompleted {
		t.Fatalf("completed enrollment: %+v %v", completed, err)
	}
	public, err := service.PublicAlumniBySlug(ctx, result.Alumni.Slug)
	if err != nil || public.CapstoneTitle != draft.Title {
		t.Fatalf("public alumni: %+v %v", public, err)
	}
	history, err := service.Mine(ctx, academy.UserID(capstoneLearnerUserID), active.ID)
	if err != nil || len(history.Revisions) != 2 || len(history.Reviews) != 2 {
		t.Fatalf("completed learner history = %+v, %v", history, err)
	}
	assertCapstonePersistence(t, ctx, pool, active.ID, result)
	unpublished, err := service.UnpublishAlumni(ctx, academy.AlumniMutationInput{ActorID: academy.UserID(academyAdminUserID), ProfileID: result.Alumni.ID, ExpectedUpdatedAt: result.Alumni.UpdatedAt, Reason: "Graduate requested removal from the public directory."})
	if err != nil || unpublished.Status != academy.AlumniProfileUnpublished {
		t.Fatalf("unpublish alumni: %+v %v", unpublished, err)
	}
	verified, err = certificates.Verify(ctx, certificate.ID)
	if err != nil || verified != certificate {
		t.Fatalf("alumni unpublication changed certificate: %+v %v", verified, err)
	}
	if _, err := service.PublicAlumniBySlug(ctx, result.Alumni.Slug); !errors.Is(err, academy.ErrAlumniProfileNotFound) {
		t.Fatalf("unpublished public lookup error = %v", err)
	}
}

func assertCapstonePersistence(t *testing.T, ctx context.Context, pool academy.AdministrationDatabase, enrollmentID academy.EnrollmentID, result academy.GraduationResult) {
	t.Helper()
	var revisions, reviews, graduations, alumni int
	if err := pool.QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM academy.capstone_revisions WHERE capstone_id=$1::uuid),(SELECT COUNT(*) FROM academy.capstone_reviews WHERE capstone_id=$1::uuid),(SELECT COUNT(*) FROM academy.graduations WHERE enrollment_id=$2::uuid),(SELECT COUNT(*) FROM academy.alumni_profiles WHERE enrollment_id=$2::uuid)`, result.Capstone.ID, enrollmentID).Scan(&revisions, &reviews, &graduations, &alumni); err != nil || revisions != 2 || reviews != 2 || graduations != 1 || alumni != 1 {
		t.Fatalf("persistence counts revisions=%d reviews=%d graduations=%d alumni=%d err=%v", revisions, reviews, graduations, alumni, err)
	}
	rows, err := pool.Query(ctx, `SELECT event_type,payload::text FROM shared.outbox_events WHERE event_type IN ($1,$2,$3)`, academy.AcademyCapstoneSubmittedEventType, academy.AcademyCapstoneReviewedEventType, academy.AcademyGraduationApprovedEventType)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		count++
		var eventType, payload string
		if err := rows.Scan(&eventType, &payload); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(payload, result.Capstone.Description) {
			t.Fatalf("event leaked capstone prose: %s", payload)
		}
		var decoded map[string]any
		if err := json.Unmarshal([]byte(payload), &decoded); err != nil || decoded["capstoneId"] != string(result.Capstone.ID) {
			t.Fatalf("event %s payload=%#v err=%v", eventType, decoded, err)
		}
	}
	if count != 5 {
		t.Fatalf("capstone event count = %d, want 5", count)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM academy.alumni_profiles WHERE id=$1::uuid`, result.Alumni.ID); err == nil {
		t.Fatal("destructive alumni delete unexpectedly accepted")
	}
}
