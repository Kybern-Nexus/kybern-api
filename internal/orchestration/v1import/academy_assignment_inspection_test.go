package v1import

import (
	"testing"
	"time"
)

func TestAcademyAssignmentSubmissionInspection(t *testing.T) {
	at := time.Now().UTC()
	for _, tt := range []struct {
		name                     string
		row                      assignmentSourceSubmission
		reason                   string
		grades, files, fallbacks int64
	}{
		{"pending", assignmentSourceSubmission{Status: ptrString(" PeNdInG "), Repository: ptrString("https://example.test/repo"), CreatedAt: &at}, "", 0, 0, 0},
		{"terminal review", assignmentSourceSubmission{Status: ptrString("passed"), Score: ptrString("100"), Repository: ptrString("https://example.test/repo"), CreatedAt: &at}, "", 1, 0, 0},
		{"unknown", assignmentSourceSubmission{Status: ptrString("other")}, "submission_status_unknown", 0, 0, 1},
		{"missing score", assignmentSourceSubmission{Status: ptrString("failed")}, "terminal_score_missing", 1, 0, 1},
		{"pending score", assignmentSourceSubmission{Status: ptrString("pending"), Score: ptrString("0")}, "pending_score_present", 0, 0, 1},
		{"negative score", assignmentSourceSubmission{Status: ptrString("failed"), Score: ptrString("-1")}, "score_out_of_range", 1, 0, 1},
		{"large score", assignmentSourceSubmission{Status: ptrString("passed"), Score: ptrString("101")}, "score_out_of_range", 1, 0, 1},
		{"malformed score", assignmentSourceSubmission{Status: ptrString("passed"), Score: ptrString("1.5")}, "score_out_of_range", 1, 0, 1},
		{"future", assignmentSourceSubmission{Status: ptrString("pending"), CreatedAt: ptrTime(at.Add(time.Second))}, "submission_timestamp_invalid", 0, 0, 0},
		{"empty artifacts", assignmentSourceSubmission{Status: ptrString("pending"), Files: ptrString("{}")}, "submission_artifacts_missing", 0, 0, 1},
		{"file requires manifest", assignmentSourceSubmission{Status: ptrString("pending"), Files: ptrString(`{"object"}`)}, "", 0, 1, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := AcademyAssignmentInspection{Reasons: map[string]int64{}}
			inspectAssignmentSubmission(tt.row, at, &r, func(reason string) { r.Reasons[reason]++ })
			if (tt.reason != "" && r.Reasons[tt.reason] != 1) || (tt.reason == "" && len(r.Reasons) != 0) || r.GradeReviewRows != tt.grades || r.FileManifestReviewRows != tt.files || r.SubmissionTimestampFallbacks != tt.fallbacks {
				t.Fatalf("unexpected report %+v", r)
			}
		})
	}
	for _, bad := range []time.Time{{}, at.Add(time.Hour)} {
		if _, e := InspectAcademyAssignments(t.Context(), "", bad); e != ErrConfig {
			t.Fatal(e)
		}
	}
}
