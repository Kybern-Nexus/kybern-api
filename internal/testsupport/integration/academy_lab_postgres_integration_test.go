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
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

const (
	labLearnerUserID      identity.UserID        = "b1000000-0000-4000-8000-000000000001"
	labBillingEvent       academy.BillingEventID = "b2000000-0000-4000-8000-000000000002"
	labDefinitionID                              = "b3000000-0000-4000-8000-000000000003"
	labSubmissionID                              = "b4000000-0000-4000-8000-000000000004"
	labRevisionOneID                             = "b5000000-0000-4000-8000-000000000005"
	labReviewOneID                               = "b6000000-0000-4000-8000-000000000006"
	labUnusedSubmissionID                        = "b7000000-0000-4000-8000-000000000007"
	labRevisionTwoID                             = "b8000000-0000-4000-8000-000000000008"
	labReviewTwoID                               = "b9000000-0000-4000-8000-000000000009"
	labWinnerID                                  = "ba000000-0000-4000-8000-00000000000a"
	labStaleReviewID                             = "bb000000-0000-4000-8000-00000000000b"
	labEarlyWinnerID                             = "bc000000-0000-4000-8000-00000000000c"
	labDuplicateWinnerID                         = "bd000000-0000-4000-8000-00000000000d"
)

func TestAcademyLabsAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool := testDatabase.OpenPool(t)
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	authorization := setupAcademyAdministrationIdentity(t, ctx, pool, base)
	users := identity.NewUserRepository(pool)
	createWorkflowUserWithStatus(t, ctx, users, labLearnerUserID, "lab-learner@example.com", base.Add(time.Millisecond), identity.UserStatusActive)
	cohort, course := createPublishedWorkflowCourse(t, ctx, pool, authorization, base)

	applicationClock := &mutableAcademyClock{now: cohort.ApplicationsOpenAt.Add(time.Minute)}
	applications, err := academy.NewApplicationEnrollmentService(academy.NewPostgreSQLApplicationEnrollmentStore(pool), postgresWorkflowIdentity{users: users, authorization: authorization}, &concurrentAcademyIDs{}, applicationClock)
	if err != nil {
		t.Fatalf("construct application service: %v", err)
	}
	application, err := applications.SubmitApplication(ctx, workflowSubmissionInput(labLearnerUserID, cohort.ID, course.ID))
	if err != nil {
		t.Fatalf("submit learner application: %v", err)
	}
	applicationClock.Advance(time.Minute)
	_, pending, err := applications.ConfirmApplicationPayment(ctx, academy.ConfirmApplicationPaymentInput{ApplicationID: application.Application.ID, BillingEventID: labBillingEvent, PayerUserID: academy.UserID(labLearnerUserID), PaidAt: applicationClock.now})
	if err != nil {
		t.Fatalf("confirm learner payment: %v", err)
	}
	active := activateEnrollmentFixture(t, ctx, pool, pending, applicationClock.now.Add(time.Minute))

	clock := &mutableAcademyClock{now: active.UpdatedAt.Add(time.Minute)}
	service, err := academy.NewLabService(academy.NewPostgreSQLLabStore(pool), identityAcademyAuthorizer{service: authorization}, &sequenceAcademyIDs{ids: []string{labDefinitionID, labSubmissionID, labRevisionOneID, labReviewOneID, labUnusedSubmissionID, labRevisionTwoID, labStaleReviewID, labReviewTwoID, labEarlyWinnerID, labWinnerID, labDuplicateWinnerID}}, clock)
	if err != nil {
		t.Fatalf("construct lab service: %v", err)
	}
	opensAt := cohort.StartsAt.Add(24 * time.Hour)
	created, err := service.Create(ctx, academy.CreateLabInput{ActorID: academy.UserID(academyLeadUserID), CourseID: course.ID, Draft: academy.BreakItLabDraft{Title: "Repair the failing production cluster", Scenario: "A rollout left the cluster unavailable.", BrokenArtifact: "apiVersion: apps/v1\nkind: Deployment", OfficialSolution: "Restore the selector and roll back safely.", OpensAt: opensAt, ClosesAt: opensAt.Add(48 * time.Hour)}})
	if err != nil || created.Phase != academy.BreakItLabPhaseDraft {
		t.Fatalf("create lab = %+v, %v", created, err)
	}
	clock.Advance(time.Millisecond)
	published, err := service.Publish(ctx, academy.UserID(academyLeadUserID), created.Lab.ID)
	if err != nil || published.Lab.Status != academy.BreakItLabStatusPublished {
		t.Fatalf("publish lab = %+v, %v", published, err)
	}

	clock.now = opensAt.Add(time.Minute)
	first, err := service.Submit(ctx, academy.SubmitLabInput{ActorID: academy.UserID(labLearnerUserID), LabID: created.Lab.ID, ProposedFix: "Patch the selector and perform a controlled rollback."})
	if err != nil || !first.Created || first.Submission.RevisionCount != 1 {
		t.Fatalf("first lab submission = %+v, %v", first, err)
	}
	clock.Advance(time.Minute)
	changes, reviewOne, err := service.Review(ctx, academy.ReviewLabInput{ActorID: academy.UserID(academyLeadUserID), SubmissionID: first.Submission.ID, ExpectedRevisionID: first.Submission.CurrentRevisionID, Decision: academy.LabReviewChangesRequested, Feedback: "Add verification and prevention steps."})
	if err != nil || changes.Submission.Status != academy.LabSubmissionChangesRequested {
		t.Fatalf("changes review = %+v %+v, %v", changes, reviewOne, err)
	}
	clock.Advance(time.Minute)
	second, err := service.Submit(ctx, academy.SubmitLabInput{ActorID: academy.UserID(labLearnerUserID), LabID: created.Lab.ID, ProposedFix: "Patch the selector, roll back, verify health, and add policy checks."})
	if err != nil || second.Created || second.Submission.RevisionCount != 2 || len(second.Submission.Revisions) != 2 || second.Submission.CurrentReviewID != nil {
		t.Fatalf("lab resubmission = %+v, %v", second, err)
	}
	clock.Advance(time.Minute)
	if _, err := pool.Exec(ctx, `UPDATE academy.enrollments SET status='completed',status_changed_at=$2,completed_at=$2,updated_at=$2 WHERE id=$1::uuid`, active.ID, clock.now); err != nil {
		t.Fatalf("complete learner before historical review: %v", err)
	}
	if _, _, err := service.Review(ctx, academy.ReviewLabInput{ActorID: academy.UserID(academyLeadUserID), SubmissionID: second.Submission.ID, ExpectedRevisionID: first.Submission.CurrentRevisionID, Decision: academy.LabReviewAccepted, Feedback: "Stale review."}); !errors.Is(err, academy.ErrLabConflict) {
		t.Fatalf("stale lab review error = %v", err)
	}
	accepted, reviewTwo, err := service.Review(ctx, academy.ReviewLabInput{ActorID: academy.UserID(academyLeadUserID), SubmissionID: second.Submission.ID, ExpectedRevisionID: second.Submission.CurrentRevisionID, Decision: academy.LabReviewAccepted, Feedback: "Complete diagnosis, recovery, and prevention."})
	if err != nil || accepted.Submission.Status != academy.LabSubmissionAccepted {
		t.Fatalf("accepted review = %+v %+v, %v", accepted, reviewTwo, err)
	}
	if _, _, err := service.SelectWinner(ctx, academy.SelectLabWinnerInput{ActorID: academy.UserID(academyLeadUserID), SubmissionID: second.Submission.ID, Citation: "Clear and production-safe response."}); !errors.Is(err, academy.ErrLabConflict) {
		t.Fatalf("early winner error = %v", err)
	}

	clock.now = created.Lab.ClosesAt.Add(time.Minute)
	won, winner, err := service.SelectWinner(ctx, academy.SelectLabWinnerInput{ActorID: academy.UserID(academyLeadUserID), SubmissionID: second.Submission.ID, Citation: "Clear and production-safe response."})
	if err != nil || won.Submission.Winner == nil || winner.ID != academy.LabWinnerID(labWinnerID) {
		t.Fatalf("winner = %+v %+v, %v", won, winner, err)
	}
	if _, _, err := service.SelectWinner(ctx, academy.SelectLabWinnerInput{ActorID: academy.UserID(academyLeadUserID), SubmissionID: second.Submission.ID, Citation: "Duplicate."}); !errors.Is(err, academy.ErrLabConflict) {
		t.Fatalf("duplicate winner error = %v", err)
	}
	public, err := service.PublicDetail(ctx, created.Lab.ID)
	if err != nil || len(public.Winners) != 1 || public.Winners[0].ProposedFix != second.Submission.Revisions[1].ProposedFix || public.Lab.OfficialSolution == "" {
		t.Fatalf("public lab = %+v, %v", public, err)
	}
	if _, _, err := service.List(ctx, academy.UserID(academyDeniedUserID), course.ID, 20, 0); !errors.Is(err, academy.ErrLabForbidden) {
		t.Fatalf("denied lab list error = %v", err)
	}
	clock.Advance(time.Minute)
	archived, err := service.Archive(ctx, academy.UserID(academyLeadUserID), created.Lab.ID)
	if err != nil || archived.Phase != academy.BreakItLabPhaseArchived || archived.Lab.ArchivedAt == nil {
		t.Fatalf("archive lab = %+v, %v", archived, err)
	}
	if public, err = service.PublicDetail(ctx, created.Lab.ID); err != nil || len(public.Winners) != 1 {
		t.Fatalf("archived public lab = %+v, %v", public, err)
	}

	if _, err := pool.Exec(ctx, `DELETE FROM academy.application_profiles WHERE application_id=(SELECT application_id FROM academy.enrollments WHERE id=$1::uuid)`, first.Submission.EnrollmentID); err != nil {
		t.Fatal(err)
	}
	public, err = service.PublicDetail(ctx, created.Lab.ID)
	if err != nil || len(public.Winners) != 1 || public.Winners[0].FirstName != "" {
		t.Fatalf("profile-independent winner = %+v, %v", public, err)
	}
	assertLabDatabaseInvariants(t, ctx, pool, created.Lab.ID, first.Submission.ID)
	assertLabEventPrivacy(t, ctx, pool, created.Lab.ID)
}

func assertLabDatabaseInvariants(t *testing.T, ctx context.Context, pool academy.AdministrationDatabase, labID academy.BreakItLabID, submissionID academy.LabSubmissionID) {
	t.Helper()
	var revisions, reviews, winners int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM academy.lab_submission_revisions WHERE submission_id=$1::uuid`, submissionID).Scan(&revisions); err != nil || revisions != 2 {
		t.Fatalf("lab revision count = %d, %v", revisions, err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM academy.lab_submission_reviews WHERE submission_id=$1::uuid`, submissionID).Scan(&reviews); err != nil || reviews != 2 {
		t.Fatalf("lab review count = %d, %v", reviews, err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM academy.lab_winners WHERE submission_id=$1::uuid`, submissionID).Scan(&winners); err != nil || winners != 1 {
		t.Fatalf("lab winner count = %d, %v", winners, err)
	}
	_, err := pool.Exec(ctx, `UPDATE academy.lab_submission_revisions SET proposed_fix='changed' WHERE submission_id=$1::uuid`, submissionID)
	assertDatabaseConstraint(t, err, "mutable lab revision")
	_, err = pool.Exec(ctx, `DELETE FROM academy.lab_winners WHERE submission_id=$1::uuid`, submissionID)
	assertDatabaseConstraint(t, err, "deleted lab winner")
	_, err = pool.Exec(ctx, `DELETE FROM academy.break_it_labs WHERE id=$1::uuid`, labID)
	assertDatabaseConstraint(t, err, "deleted lab")
}

func assertLabEventPrivacy(t *testing.T, ctx context.Context, pool academy.AdministrationDatabase, labID academy.BreakItLabID) {
	t.Helper()
	rows, err := pool.Query(ctx, `SELECT payload FROM shared.outbox_events WHERE subject=$1 ORDER BY occurred_at,id`, labID)
	if err != nil {
		t.Fatalf("query lab events: %v", err)
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		count++
		var payload []byte
		if err := rows.Scan(&payload); err != nil {
			t.Fatalf("scan lab event: %v", err)
		}
		encoded := string(payload)
		if strings.Contains(encoded, "selector") || strings.Contains(encoded, "production-safe") || strings.Contains(encoded, "Ada") {
			t.Errorf("lab event leaks protected content: %s", encoded)
		}
		var decoded map[string]any
		if err := json.Unmarshal(payload, &decoded); err != nil || decoded["labId"] != string(labID) {
			t.Errorf("lab event payload = %#v, %v", decoded, err)
		}
	}
	if count != 8 {
		t.Fatalf("lab event count = %d, want 8", count)
	}
}
