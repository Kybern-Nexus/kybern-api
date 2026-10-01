package v1import

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func assignmentHistoryReviewConfig() AcademyAssignmentHistoryReview {
	b := validConfig()
	b.Scope = AcademyAssignmentHistoryScope
	b.SourceRows = 1
	b.CutoverAt = time.Now().UTC().Add(-time.Hour)
	yes := true
	return AcademyAssignmentHistoryReview{Config: b, Policy: "read_only_legacy", ReviewedAt: time.Now().UTC().Add(-time.Minute), Definitions: []AssignmentHistoryDecision{{SourceID: "1", EvidenceRef: "migration/assignment-1", PreserveAsRecorded: &yes}}, Submissions: []AssignmentHistoryDecision{{SourceID: uuid.NewString(), EvidenceRef: "migration/result-1", PreserveAsRecorded: &yes}}}
}

func TestAssignmentHistoryReviewSignature(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	verify := func(c AcademyAssignmentHistoryReview) error {
		raw, _ := json.Marshal(c)
		_, e := VerifyAcademyAssignmentHistory(raw, ed25519.Sign(priv, raw), pub, time.Now())
		return e
	}
	if e := verify(assignmentHistoryReviewConfig()); e != nil {
		t.Fatal(e)
	}
	for name, change := range map[string]func(*AcademyAssignmentHistoryReview){
		"live policy":        func(c *AcademyAssignmentHistoryReview) { c.Policy = "live" },
		"historical review":  func(c *AcademyAssignmentHistoryReview) { c.ReviewedAt = c.CutoverAt },
		"future":             func(c *AcademyAssignmentHistoryReview) { c.ReviewedAt = time.Now().Add(time.Hour) },
		"version":            func(c *AcademyAssignmentHistoryReview) { c.Version = 2 },
		"empty definitions":  func(c *AcademyAssignmentHistoryReview) { c.Definitions = nil },
		"missing assent":     func(c *AcademyAssignmentHistoryReview) { c.Submissions[0].PreserveAsRecorded = nil },
		"false assent":       func(c *AcademyAssignmentHistoryReview) { no := false; c.Definitions[0].PreserveAsRecorded = &no },
		"missing evidence":   func(c *AcademyAssignmentHistoryReview) { c.Submissions[0].EvidenceRef = "" },
		"missing submission": func(c *AcademyAssignmentHistoryReview) { c.Submissions = nil },
		"duplicate":          func(c *AcademyAssignmentHistoryReview) { c.Definitions = append(c.Definitions, c.Definitions[0]) },
	} {
		t.Run(name, func(t *testing.T) {
			c := assignmentHistoryReviewConfig()
			change(&c)
			if verify(c) == nil {
				t.Fatal("invalid review accepted")
			}
		})
	}
	raw, _ := json.Marshal(assignmentHistoryReviewConfig())
	for _, bad := range []string{string(raw) + " {}", strings.Replace(string(raw), `"version":1`, `"version":1,"version":1`, 1), strings.Replace(string(raw), `"policy":`, `"grader_user_id":"invented","policy":`, 1), strings.Replace(string(raw), `"policy":`, `"override_score":100,"policy":`, 1)} {
		if _, e := VerifyAcademyAssignmentHistory([]byte(bad), ed25519.Sign(priv, []byte(bad)), pub, time.Now()); e == nil {
			t.Fatal("unknown or ambiguous input accepted")
		}
	}
	if _, e := VerifyAcademyAssignmentHistory(append(raw, ' '), ed25519.Sign(priv, raw), pub, time.Now()); e == nil {
		t.Fatal("tamper accepted")
	}
	if _, e := ValidateAcademyAssignmentHistory(t.Context(), VerifiedAcademyAssignmentHistory{}, "", ""); e != ErrConfig {
		t.Fatal(e)
	}
}

func TestAssignmentHistoryRows(t *testing.T) {
	c := assignmentHistoryReviewConfig()
	created := c.CutoverAt.Add(-48 * time.Hour)
	due := c.CutoverAt.Add(-24 * time.Hour)
	submitted := due.Add(time.Hour)
	w := assignmentSourceWeek{ID: ptrString("1"), Title: ptrString("Assignment"), Instructions: ptrString("Original instructions"), CreatedAt: &created, UpdatedAt: &created, DueAt: &due}
	s := assignmentSourceSubmission{ID: ptrString(c.Submissions[0].SourceID), WeekID: w.ID, Repository: ptrString("https://example.test/repo"), CreatedAt: &submitted}
	if late, e := validateAssignmentHistoryRows(c, map[string]assignmentSourceWeek{"1": w}, []assignmentSourceSubmission{s}); e != nil || late != 1 {
		t.Fatal(late, e)
	}
	for name, change := range map[string]func(*assignmentSourceWeek, *assignmentSourceSubmission){
		"missing instruction": func(w *assignmentSourceWeek, s *assignmentSourceSubmission) { w.Instructions = nil },
		"missing created":     func(w *assignmentSourceWeek, s *assignmentSourceSubmission) { w.CreatedAt = nil },
		"missing updated":     func(w *assignmentSourceWeek, s *assignmentSourceSubmission) { w.UpdatedAt = nil },
		"missing due":         func(w *assignmentSourceWeek, s *assignmentSourceSubmission) { w.DueAt = nil },
		"still open": func(w *assignmentSourceWeek, s *assignmentSourceSubmission) {
			w.DueAt = ptrTime(c.CutoverAt.Add(time.Second))
		},
		"too long": func(w *assignmentSourceWeek, s *assignmentSourceSubmission) {
			w.Instructions = ptrString(strings.Repeat("x", 20001))
		},
		"missing submission time": func(w *assignmentSourceWeek, s *assignmentSourceSubmission) { s.CreatedAt = nil },
		"before week": func(w *assignmentSourceWeek, s *assignmentSourceSubmission) {
			s.CreatedAt = ptrTime(created.Add(-time.Second))
		},
		"unsafe repo": func(w *assignmentSourceWeek, s *assignmentSourceSubmission) {
			s.Repository = ptrString("https://user:password@example.test/repo")
		},
		"long comment": func(w *assignmentSourceWeek, s *assignmentSourceSubmission) {
			s.Comment = ptrString(strings.Repeat("x", 4001))
		},
		"unreviewed": func(w *assignmentSourceWeek, s *assignmentSourceSubmission) { s.ID = ptrString(uuid.NewString()) },
	} {
		t.Run(name, func(t *testing.T) {
			wc, sc := w, s
			change(&wc, &sc)
			if _, e := validateAssignmentHistoryRows(c, map[string]assignmentSourceWeek{"1": wc}, []assignmentSourceSubmission{sc}); e == nil {
				t.Fatal("unresolved history accepted")
			}
		})
	}
}
