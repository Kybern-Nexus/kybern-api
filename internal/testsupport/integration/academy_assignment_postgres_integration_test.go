package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/mediastore"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/testsupport/integration"
	"github.com/Kybern-Nexus/kybern-api/migrations"
)

const (
	assignmentLearnerUserID      identity.UserID        = "a1000000-0000-4000-8000-000000000001"
	assignmentBillingEvent       academy.BillingEventID = "a2000000-0000-4000-8000-000000000002"
	assignmentDefinitionID                              = "a3000000-0000-4000-8000-000000000003"
	assignmentSubmissionID                              = "a4000000-0000-4000-8000-000000000004"
	assignmentRevisionOneID                             = "a5000000-0000-4000-8000-000000000005"
	assignmentFileOneID                                 = "a6000000-0000-4000-8000-000000000006"
	assignmentUnusedSubmissionID                        = "a7000000-0000-4000-8000-000000000007"
	assignmentRevisionTwoID                             = "a8000000-0000-4000-8000-000000000008"
	assignmentFileTwoID                                 = "a9000000-0000-4000-8000-000000000009"
	assignmentGradeOneID                                = "aa000000-0000-4000-8000-00000000000a"
	assignmentGradeTwoID                                = "ab000000-0000-4000-8000-00000000000b"
	assignmentGradeCorrectionID                         = "ac000000-0000-4000-8000-00000000000c"
)

func TestAcademyAssignmentsAgainstPostgreSQL(t *testing.T) {
	testDatabase := integration.NewPostgreSQL(t, integration.WithMigrations(migrations.Files))
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	pool := testDatabase.OpenPool(t)
	base := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	authorization := setupAcademyAdministrationIdentity(t, ctx, pool, base)
	users := identity.NewUserRepository(pool)
	createWorkflowUserWithStatus(t, ctx, users, assignmentLearnerUserID, "assignment-learner@example.com", base.Add(time.Millisecond), identity.UserStatusActive)
	cohort, course := createPublishedWorkflowCourse(t, ctx, pool, authorization, base)

	applicationClock := &mutableAcademyClock{now: cohort.ApplicationsOpenAt.Add(time.Minute)}
	applications, err := academy.NewApplicationEnrollmentService(
		academy.NewPostgreSQLApplicationEnrollmentStore(pool),
		postgresWorkflowIdentity{users: users, authorization: authorization},
		&concurrentAcademyIDs{}, applicationClock,
	)
	if err != nil {
		t.Fatalf("construct application service: %v", err)
	}
	application, err := applications.SubmitApplication(ctx, workflowSubmissionInput(assignmentLearnerUserID, cohort.ID, course.ID))
	if err != nil {
		t.Fatalf("submit learner application: %v", err)
	}
	applicationClock.Advance(time.Minute)
	_, pending, err := applications.ConfirmApplicationPayment(ctx, academy.ConfirmApplicationPaymentInput{
		ApplicationID: application.Application.ID, BillingEventID: assignmentBillingEvent,
		PayerUserID: academy.UserID(assignmentLearnerUserID), PaidAt: applicationClock.now,
	})
	if err != nil {
		t.Fatalf("confirm learner payment: %v", err)
	}
	active := activateEnrollmentFixture(t, ctx, pool, pending, applicationClock.now.Add(time.Minute))

	clock := &mutableAcademyClock{now: active.UpdatedAt.Add(time.Minute)}
	service, err := academy.NewAssignmentService(
		academy.NewPostgreSQLAssignmentStore(pool), identityAcademyAuthorizer{service: authorization},
		&sequenceAcademyIDs{ids: []string{
			assignmentDefinitionID, "ad000000-0000-4000-8000-00000000000d", assignmentSubmissionID, assignmentRevisionOneID, assignmentFileOneID,
			assignmentGradeOneID, "ae000000-0000-4000-8000-00000000000e", assignmentUnusedSubmissionID, assignmentRevisionTwoID, assignmentFileTwoID,
			assignmentGradeTwoID, assignmentGradeCorrectionID,
		}}, clock,
	)
	if err != nil {
		t.Fatalf("construct assignment service: %v", err)
	}
	service.ConfigureMedia(mediastore.New(t))
	opensAt := cohort.StartsAt.Add(24 * time.Hour)
	created, err := service.Create(ctx, academy.CreateAssignmentInput{
		ActorID: academy.UserID(academyLeadUserID), CourseID: course.ID,
		CurriculumWeekID: academy.CurriculumWeekID(workflowCurriculumWeekID),
		Draft:            academy.AssignmentDraft{Position: 1, Title: "Deploy a secure service", Instructions: "Submit the repository and deployment evidence.", OpensAt: opensAt, DueAt: opensAt.Add(48 * time.Hour), MaximumScore: 100, PassingScore: 70, RepositoryRequired: true, FilesAllowed: true, MaximumFiles: 2},
	})
	if err != nil {
		t.Fatalf("create assignment: %v", err)
	}

	clock.now = opensAt.Add(time.Minute)
	uploadedOne, err := service.UploadFile(ctx, academy.UserID(assignmentLearnerUserID), created.Assignment.ID, "evidence-one.pdf", strings.NewReader("%PDF-1.7\nSynthetic evidence one\n%%EOF"))
	if err != nil {
		t.Fatal(err)
	}
	first, err := service.Submit(ctx, academy.SubmitAssignmentInput{
		ActorID: academy.UserID(assignmentLearnerUserID), AssignmentID: created.Assignment.ID,
		RepositoryURL: "https://github.com/example/secure-service", Comment: "First attempt",
		Files: []academy.AssignmentFileDraft{uploadedOne},
	})
	if err != nil || !first.Created || first.Submission.RevisionCount != 1 {
		t.Fatalf("first submission = %+v, %v", first, err)
	}

	clock.Advance(time.Minute)
	failed, firstGrade, err := service.Grade(ctx, academy.GradeAssignmentInput{
		ActorID: academy.UserID(academyLeadUserID), SubmissionID: first.Submission.ID,
		ExpectedRevisionID: first.Submission.CurrentRevisionID, Score: 40, Feedback: "Deployment evidence is incomplete.",
	})
	if err != nil || firstGrade.Outcome != academy.AssignmentSubmissionFailed || failed.Submission.Status != academy.AssignmentSubmissionFailed {
		t.Fatalf("failed grade = %+v %+v, %v", failed, firstGrade, err)
	}

	clock.Advance(time.Minute)
	uploadedTwo, err := service.UploadFile(ctx, academy.UserID(assignmentLearnerUserID), created.Assignment.ID, "evidence-two.pdf", strings.NewReader("%PDF-1.7\nSynthetic evidence two\n%%EOF"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.Submit(ctx, academy.SubmitAssignmentInput{
		ActorID: academy.UserID(assignmentLearnerUserID), AssignmentID: created.Assignment.ID,
		RepositoryURL: "https://github.com/example/secure-service", Comment: "Corrected deployment",
		Files: []academy.AssignmentFileDraft{uploadedTwo},
	})
	if err != nil || second.Created || second.Submission.ID != first.Submission.ID || second.Submission.RevisionCount != 2 || len(second.Submission.Revisions) != 2 || second.Submission.CurrentGradeID != nil {
		t.Fatalf("resubmission = %+v, %v", second, err)
	}

	for _, actor := range []academy.UserID{academy.UserID(assignmentLearnerUserID), academy.UserID(academyLeadUserID)} {
		for _, revision := range second.Submission.Revisions {
			body, _, err := service.OpenFile(ctx, actor, second.Submission.ID, revision.Files[0].ID)
			if err != nil {
				t.Fatal(err)
			}
			contents, err := io.ReadAll(body)
			body.Close()
			if err != nil || !strings.HasPrefix(string(contents), "%PDF-1.7") {
				t.Fatal("private revision read failed")
			}
		}
	}
	if _, _, err := service.OpenFile(ctx, academy.UserID(academyDeniedUserID), second.Submission.ID, first.Submission.Revisions[0].Files[0].ID); !errors.Is(err, academy.ErrAssignmentForbidden) {
		t.Fatalf("unauthorized read: %v", err)
	}
	if _, _, err := service.OpenFile(ctx, academy.UserID(assignmentLearnerUserID), second.Submission.ID, "ffffffff-ffff-4fff-8fff-ffffffffffff"); !errors.Is(err, academy.ErrAssignmentSubmissionNotFound) {
		t.Fatalf("foreign file read: %v", err)
	}
	clock.Advance(time.Minute)
	if _, _, err := service.Grade(ctx, academy.GradeAssignmentInput{ActorID: academy.UserID(academyLeadUserID), SubmissionID: second.Submission.ID, ExpectedRevisionID: first.Submission.CurrentRevisionID, Score: 80, Feedback: "Stale grade."}); !errors.Is(err, academy.ErrAssignmentConflict) {
		t.Fatalf("stale revision grade error = %v", err)
	}
	passed, secondGrade, err := service.Grade(ctx, academy.GradeAssignmentInput{ActorID: academy.UserID(academyLeadUserID), SubmissionID: second.Submission.ID, ExpectedRevisionID: second.Submission.CurrentRevisionID, Score: 80, Feedback: "All required evidence is present."})
	if err != nil || passed.Submission.Status != academy.AssignmentSubmissionPassed || secondGrade.Outcome != academy.AssignmentSubmissionPassed {
		t.Fatalf("passing grade = %+v %+v, %v", passed, secondGrade, err)
	}

	clock.Advance(time.Minute)
	corrected, correction, err := service.Grade(ctx, academy.GradeAssignmentInput{ActorID: academy.UserID(academyLeadUserID), SubmissionID: second.Submission.ID, ExpectedRevisionID: second.Submission.CurrentRevisionID, ExpectedCurrentGradeID: &secondGrade.ID, Score: 90, Feedback: "Score corrected after rubric review."})
	if err != nil || correction.SupersedesGradeID == nil || *correction.SupersedesGradeID != secondGrade.ID || len(corrected.Submission.Grades) != 3 {
		t.Fatalf("grade correction = %+v %+v, %v", corrected, correction, err)
	}
	if _, err := service.Submit(ctx, academy.SubmitAssignmentInput{ActorID: academy.UserID(assignmentLearnerUserID), AssignmentID: created.Assignment.ID, RepositoryURL: "https://github.com/example/secure-service"}); !errors.Is(err, academy.ErrAssignmentConflict) {
		t.Fatalf("passed resubmission error = %v", err)
	}

	if _, err := service.UploadFile(ctx, academy.UserID(assignmentLearnerUserID), created.Assignment.ID, "more.pdf", strings.NewReader("%PDF-1.7")); !errors.Is(err, academy.ErrAssignmentConflict) {
		t.Fatalf("passed upload: %v", err)
	}
	mine, err := service.MySubmission(ctx, academy.UserID(assignmentLearnerUserID), created.Assignment.ID)
	if err != nil || mine.Submission.ID != first.Submission.ID {
		t.Fatalf("learner submission = %+v, %v", mine, err)
	}
	roster, err := service.ListSubmissions(ctx, academy.UserID(academyLeadUserID), created.Assignment.ID, 20, 0)
	if err != nil || roster.Total != 1 || len(roster.Items) != 1 || roster.Items[0].FirstName != "Ada" {
		t.Fatalf("submission roster = %+v, %v", roster, err)
	}
	if _, _, err := service.List(ctx, academy.UserID(academyDeniedUserID), course.ID, 20, 0); !errors.Is(err, academy.ErrAssignmentForbidden) {
		t.Fatalf("denied assignment list error = %v", err)
	}

	if _, err := pool.Exec(ctx, `DELETE FROM academy.application_profiles WHERE application_id=(SELECT application_id FROM academy.enrollments WHERE id=$1::uuid)`, first.Submission.EnrollmentID); err != nil {
		t.Fatal(err)
	}
	roster, err = service.ListSubmissions(ctx, academy.UserID(academyLeadUserID), created.Assignment.ID, 20, 0)
	if err != nil || roster.Total != 1 || len(roster.Items) != 1 || roster.Items[0].FirstName != "" {
		t.Fatalf("profile-independent roster = %+v, %v", roster, err)
	}
	assertAssignmentDatabaseInvariants(t, ctx, pool, created.Assignment, first.Submission.ID)
	assertAssignmentEventPrivacy(t, ctx, pool, created.Assignment.ID)
}

func assertAssignmentDatabaseInvariants(t *testing.T, ctx context.Context, pool academy.AdministrationDatabase, assignment academy.Assignment, submissionID academy.AssignmentSubmissionID) {
	t.Helper()
	var revisions, grades int
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM academy.assignment_submission_revisions WHERE submission_id=$1::uuid`, submissionID).Scan(&revisions); err != nil || revisions != 2 {
		t.Fatalf("revision count = %d, %v", revisions, err)
	}
	if err := pool.QueryRow(ctx, `SELECT COUNT(*) FROM academy.assignment_grades WHERE submission_id=$1::uuid`, submissionID).Scan(&grades); err != nil || grades != 3 {
		t.Fatalf("grade count = %d, %v", grades, err)
	}
	_, err := pool.Exec(ctx, `UPDATE academy.assignment_submission_revisions SET comment='changed' WHERE submission_id=$1::uuid`, submissionID)
	assertDatabaseConstraint(t, err, "mutable assignment revision")
	_, err = pool.Exec(ctx, `DELETE FROM academy.assignment_grades WHERE submission_id=$1::uuid`, submissionID)
	assertDatabaseConstraint(t, err, "deleted assignment grade")
	_, err = pool.Exec(ctx, `UPDATE academy.assignments SET title='changed',updated_at=updated_at+INTERVAL '1 second' WHERE id=$1::uuid`, assignment.ID)
	assertDatabaseConstraint(t, err, "assignment changed after submission")
}

func assertAssignmentEventPrivacy(t *testing.T, ctx context.Context, pool academy.AdministrationDatabase, assignmentID academy.AssignmentID) {
	t.Helper()
	rows, err := pool.Query(ctx, `SELECT event_type,payload FROM shared.outbox_events WHERE subject=$1 ORDER BY occurred_at,id`, assignmentID)
	if err != nil {
		t.Fatalf("query assignment events: %v", err)
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		count++
		var eventType string
		var payload []byte
		if err := rows.Scan(&eventType, &payload); err != nil {
			t.Fatalf("scan assignment event: %v", err)
		}
		encoded := string(payload)
		if strings.Contains(encoded, "github.com") || strings.Contains(encoded, "evidence-") || strings.Contains(encoded, "Deployment evidence") || strings.Contains(encoded, "Ada") {
			t.Errorf("assignment event leaks protected content: %s", encoded)
		}
		var decoded map[string]any
		if err := json.Unmarshal(payload, &decoded); err != nil || decoded["academyAssignmentId"] != string(assignmentID) {
			t.Errorf("assignment event payload = %#v, %v", decoded, err)
		}
		_ = eventType
	}
	if count != 6 {
		t.Fatalf("assignment event count = %d, want 6", count)
	}
}
