package academy

import (
	"errors"
	"testing"
	"time"
)

func TestBreakItLabLifecycleAndWinnerRules(t *testing.T) {
	base := time.Date(2026, 8, 20, 10, 0, 0, 0, time.UTC)
	lab, err := NewBreakItLab("10000000-0000-4000-8000-000000000001", testCourseID, BreakItLabDraft{
		Title: "Recover production", Scenario: "A rollout failed.", BrokenArtifact: "kind: Deployment",
		OfficialSolution: "Restore the selector.", OpensAt: base.Add(time.Hour), ClosesAt: base.Add(2 * time.Hour),
	}, testInstructorID, base)
	if err != nil || lab.Phase(base) != BreakItLabPhaseDraft {
		t.Fatalf("new lab = %+v, %v", lab, err)
	}
	lab.Status = BreakItLabStatusPublished
	publishedAt := base.Add(time.Minute)
	lab.PublishedAt = &publishedAt
	publisher := testInstructorID
	lab.PublishedByUserID = &publisher
	lab.UpdatedAt = publishedAt
	if err := lab.Validate(); err != nil {
		t.Fatalf("published lab: %v", err)
	}
	if lab.Phase(base.Add(90*time.Minute)) != BreakItLabPhaseOpen || lab.Phase(base.Add(3*time.Hour)) != BreakItLabPhaseClosed {
		t.Fatal("published lab phase did not follow its UTC window")
	}

	revision, err := NewLabSubmissionRevision("20000000-0000-4000-8000-000000000002", "30000000-0000-4000-8000-000000000003", 1, "Restore and verify the selector.", base.Add(90*time.Minute))
	if err != nil {
		t.Fatalf("new revision: %v", err)
	}
	submission := LabSubmission{ID: revision.SubmissionID, LabID: lab.ID, EnrollmentID: "40000000-0000-4000-8000-000000000004", CourseID: lab.CourseID, UserID: "50000000-0000-4000-8000-000000000005", CurrentRevisionID: revision.ID, Status: LabSubmissionPending, RevisionCount: 1, SubmittedAt: revision.SubmittedAt, UpdatedAt: revision.SubmittedAt}
	review, err := NewLabSubmissionReview("60000000-0000-4000-8000-000000000006", submission, revision.ID, testInstructorID, LabReviewAccepted, "Complete recovery.", nil, base.Add(100*time.Minute))
	if err != nil {
		t.Fatalf("new review: %v", err)
	}
	submission.Status = LabSubmissionAccepted
	submission.CurrentReviewID = &review.ID
	submission.Reviews = []LabSubmissionReview{review}
	if _, err := NewLabWinner("70000000-0000-4000-8000-000000000007", lab, submission, testInstructorID, "Clear response.", base.Add(110*time.Minute)); !errors.Is(err, ErrLabConflict) {
		t.Fatalf("early winner error = %v", err)
	}
	winner, err := NewLabWinner("70000000-0000-4000-8000-000000000007", lab, submission, testInstructorID, "Clear response.", base.Add(3*time.Hour))
	if err != nil || winner.ReviewID != review.ID {
		t.Fatalf("closed-lab winner = %+v, %v", winner, err)
	}
}

func TestBreakItLabRejectsMutablePublishedContentAndInvalidFixes(t *testing.T) {
	base := time.Date(2026, 8, 20, 10, 0, 0, 0, time.UTC)
	lab, err := NewBreakItLab("10000000-0000-4000-8000-000000000001", testCourseID, BreakItLabDraft{Title: "Recover production", Scenario: "A rollout failed.", BrokenArtifact: "kind: Deployment", OfficialSolution: "Restore the selector.", OpensAt: base.Add(time.Hour), ClosesAt: base.Add(2 * time.Hour)}, testInstructorID, base)
	if err != nil {
		t.Fatalf("new lab: %v", err)
	}
	if _, err := lab.Update(BreakItLabDraft{Title: "", Scenario: lab.Scenario, BrokenArtifact: lab.BrokenArtifact, OfficialSolution: lab.OfficialSolution, OpensAt: lab.OpensAt, ClosesAt: lab.ClosesAt}, base, base.Add(time.Minute)); !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("blank title error = %v", err)
	}
	if _, err := NewLabSubmissionRevision("20000000-0000-4000-8000-000000000002", "30000000-0000-4000-8000-000000000003", 1, " ", base.Add(time.Minute)); !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("blank fix error = %v", err)
	}
}
