package academy

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestLegacyAssignmentEvidencePreservesIndependentResults(t *testing.T) {
	str := func(s string) *string { return &s }
	at := time.Now().UTC().Add(-time.Hour)
	p := LegacyAssignmentProvenance{RunID: "d7000000-0000-4000-8000-000000000001", ActorID: "d7000000-0000-4000-8000-000000000002", CutoverAt: at.Add(time.Minute), ReviewedAt: at.Add(2 * time.Minute)}
	r := LegacyAssignmentResult{ID: "d7000000-0000-4000-8000-000000000003", DefinitionID: "d7000000-0000-4000-8000-000000000004", EnrollmentID: "d7000000-0000-4000-8000-000000000005", CourseID: "d7000000-0000-4000-8000-000000000006", UserID: "d7000000-0000-4000-8000-000000000007", EvidenceRef: "learning/review", Source: LegacyAssignmentResultEvidence{ID: str("d7000000-0000-4000-8000-000000000008"), StudentID: str("d7000000-0000-4000-8000-000000000009"), WeekID: str("1"), CreatedAt: &at, Repository: str("https://example.test/original"), Status: str("passed"), Score: str("40"), Comment: str(" original comment "), Feedback: nil}}
	if err := r.Validate(p); err != nil {
		t.Fatal(err)
	}
	r.Source.Status = str("failed")
	r.Source.Score = str("90")
	if err := r.Validate(p); err != nil {
		t.Fatal("invented score threshold", err)
	}
	r.Source.Status = str("pending")
	r.Source.Score = nil
	if err := r.Validate(p); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(r.Source)
	if !strings.Contains(string(raw), `"admin_feedback":null`) || !strings.Contains(string(raw), `"comment":" original comment "`) {
		t.Fatal("null/whitespace source evidence changed")
	}
	if strings.Contains(fmt.Sprintf("%+v", r), "original comment") {
		t.Fatal("formatter leaks source content")
	}
	for name, mutate := range map[string]func(*LegacyAssignmentResult){
		"pending scored":         func(r *LegacyAssignmentResult) { r.Source.Score = str("40") },
		"terminal missing score": func(r *LegacyAssignmentResult) { r.Source.Status = str("passed") },
		"missing student":        func(r *LegacyAssignmentResult) { r.Source.StudentID = nil },
		"unsafe repository":      func(r *LegacyAssignmentResult) { r.Source.Repository = str("http://unsafe.test") },
		"no artifacts":           func(r *LegacyAssignmentResult) { r.Source.Repository = nil },
		"unknown timestamp":      func(r *LegacyAssignmentResult) { r.Source.CreatedAt = nil },
	} {
		t.Run(name, func(t *testing.T) {
			copy := r
			mutate(&copy)
			if copy.Validate(p) == nil {
				t.Fatal("invalid historical result accepted")
			}
		})
	}
}
