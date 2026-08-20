package academy

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestAssignmentArtifactsAndGradeDerivation(t *testing.T) {
	base := time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC)
	assignment := Assignment{
		ID: "10000000-0000-4000-8000-000000000001", CourseID: "20000000-0000-4000-8000-000000000002",
		CurriculumVersionID: "30000000-0000-4000-8000-000000000003", CurriculumWeekID: "40000000-0000-4000-8000-000000000004",
		Position: 1, Title: "Secure deployment", Instructions: "Provide repository and evidence.", OpensAt: base.Add(time.Hour), DueAt: base.Add(2 * time.Hour),
		MaximumScore: 100, PassingScore: 70, RepositoryRequired: true, FilesAllowed: true, MaximumFiles: 2,
		CreatedByUserID: "50000000-0000-4000-8000-000000000005", CreatedAt: base, UpdatedAt: base,
	}
	if err := assignment.Validate(); err != nil {
		t.Fatalf("valid assignment: %v", err)
	}
	userID := UserID("60000000-0000-4000-8000-000000000006")
	revision, err := NewAssignmentSubmissionRevision(
		"70000000-0000-4000-8000-000000000007", "80000000-0000-4000-8000-000000000008", 1,
		"https://github.com/example/secure", "Evidence attached.",
		[]AssignmentSubmissionFileID{"90000000-0000-4000-8000-000000000009"},
		[]AssignmentFileDraft{{ObjectKey: "assignments/" + string(userID) + "/evidence.pdf", Filename: "evidence.pdf", ContentType: "application/pdf", SizeBytes: 12, SHA256: strings.Repeat("a", 64)}},
		assignment, userID, base.Add(90*time.Minute),
	)
	if err != nil || len(revision.Files) != 1 {
		t.Fatalf("valid revision = %+v, %v", revision, err)
	}

	submission := AssignmentSubmission{ID: revision.SubmissionID, AssignmentID: assignment.ID, EnrollmentID: "a0000000-0000-4000-8000-00000000000a", CourseID: assignment.CourseID, UserID: userID, CurrentRevisionID: revision.ID, Status: AssignmentSubmissionPending, RevisionCount: 1, SubmittedAt: revision.SubmittedAt, UpdatedAt: revision.SubmittedAt}
	grade, err := NewAssignmentGrade("b0000000-0000-4000-8000-00000000000b", submission, revision.ID, assignment.CreatedByUserID, 69, "More evidence is required.", nil, assignment, base.Add(100*time.Minute))
	if err != nil || grade.Outcome != AssignmentSubmissionFailed {
		t.Fatalf("failing grade = %+v, %v", grade, err)
	}
	grade, err = NewAssignmentGrade("c0000000-0000-4000-8000-00000000000c", submission, revision.ID, assignment.CreatedByUserID, 70, "Threshold met.", nil, assignment, base.Add(101*time.Minute))
	if err != nil || grade.Outcome != AssignmentSubmissionPassed {
		t.Fatalf("passing grade = %+v, %v", grade, err)
	}
}

func TestAssignmentRejectsUnsafeArtifactReferences(t *testing.T) {
	base := time.Date(2026, 8, 19, 12, 0, 0, 0, time.UTC)
	file := AssignmentSubmissionFile{ID: "10000000-0000-4000-8000-000000000001", RevisionID: "20000000-0000-4000-8000-000000000002", Position: 1, ObjectKey: "assignments/30000000-0000-4000-8000-000000000003/../secret", Filename: "../secret", ContentType: "Application/PDF", SizeBytes: 1, SHA256: strings.Repeat("a", 64), CreatedAt: base}
	if err := file.Validate("30000000-0000-4000-8000-000000000003"); !errors.Is(err, ErrInvalidModel) {
		t.Fatalf("unsafe file error = %v", err)
	}
	for _, value := range []string{"http://github.com/example/repo", "https://user:secret@example.com/repo", "https://example.com/repo#token"} {
		if err := validateAssignmentRepositoryURL(value); !errors.Is(err, ErrInvalidModel) {
			t.Errorf("unsafe repository %q error = %v", value, err)
		}
	}
}
