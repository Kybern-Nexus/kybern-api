package academy

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestLegacyCapstoneGraphFormattingIsRedacted(t *testing.T) {
	g := legacyCapstoneFixture(t)
	for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
		value := fmt.Sprintf(verb, g)
		if value != "[REDACTED LEGACY CAPSTONE GRAPH]" || strings.Contains(value, g.Alumni.DisplayName) {
			t.Fatalf("graph formatting leaked private history: %s", value)
		}
	}
}

func legacyCapstoneFixture(t *testing.T) LegacyCapstoneGraph {
	t.Helper()
	base := time.Date(2026, 8, 24, 12, 0, 0, 0, time.UTC)
	e := activeEnrollmentFixture(base)
	c, err := NewCapstone("81000000-0000-4000-8000-000000000001", e, CapstoneDraft{Title: "Historical platform", Description: "Preserved project description", RepositoryURL: "https://github.com/example/platform"}, base.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	r, err := c.Submit("81000000-0000-4000-8000-000000000002", base.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	review, err := c.Review("81000000-0000-4000-8000-000000000003", "81000000-0000-4000-8000-000000000004", CapstoneReviewApproved, "Historical reviewed approval", c.UpdatedAt, base.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	c.Revisions, c.Reviews = []CapstoneRevision{r}, []CapstoneReview{review}
	d := Graduation{ID: "81000000-0000-4000-8000-000000000005", CapstoneID: c.ID, RevisionID: r.ID, EnrollmentID: e.ID, CohortID: e.CohortID, CourseID: e.CourseID, UserID: e.UserID, ApprovedByUserID: review.ReviewerUserID, ApprovedAt: review.DecidedAt}
	a := AlumniProfile{ID: "81000000-0000-4000-8000-000000000006", GraduationID: d.ID, EnrollmentID: e.ID, CohortID: e.CohortID, CourseID: e.CourseID, UserID: e.UserID, Slug: "historical-graduate", DisplayName: "Historical Graduate", CohortName: "Cohort One", CourseName: "DevOps", CapstoneTitle: c.Title, CapstoneDescription: c.Description, RepositoryURL: c.RepositoryURL, Status: AlumniProfilePublished, CreatedAt: d.ApprovedAt, UpdatedAt: d.ApprovedAt}
	return LegacyCapstoneGraph{Capstone: c, Graduation: &d, Alumni: &a, ExpectedEnrollmentUpdatedAt: e.UpdatedAt}
}

func TestLegacyCapstoneGraphRejectsInventedOrMismatchedHistory(t *testing.T) {
	for name, mutate := range map[string]func(*LegacyCapstoneGraph){
		"missing revision":            func(g *LegacyCapstoneGraph) { g.Capstone.Revisions = nil },
		"invented revisions":          func(g *LegacyCapstoneGraph) { g.Capstone.RevisionCount = 2 },
		"missing review":              func(g *LegacyCapstoneGraph) { g.Capstone.Reviews = nil },
		"missing reviewer":            func(g *LegacyCapstoneGraph) { g.Capstone.Reviews[0].ReviewerUserID = "" },
		"self approval":               func(g *LegacyCapstoneGraph) { g.Capstone.Reviews[0].ReviewerUserID = g.Capstone.UserID },
		"wrong revision content":      func(g *LegacyCapstoneGraph) { g.Capstone.Revisions[0].Title = "Not the surviving source snapshot" },
		"review before submission":    func(g *LegacyCapstoneGraph) { g.Capstone.Reviews[0].DecidedAt = g.Capstone.CreatedAt.Add(-time.Second) },
		"missing graduation":          func(g *LegacyCapstoneGraph) { g.Graduation = nil },
		"wrong graduate":              func(g *LegacyCapstoneGraph) { g.Graduation.UserID = g.Graduation.ApprovedByUserID },
		"wrong approval actor":        func(g *LegacyCapstoneGraph) { g.Graduation.ApprovedByUserID = g.Capstone.UserID },
		"wrong approval time":         func(g *LegacyCapstoneGraph) { g.Graduation.ApprovedAt = g.Graduation.ApprovedAt.Add(time.Hour) },
		"wrong public identity":       func(g *LegacyCapstoneGraph) { g.Alumni.UserID = g.Graduation.ApprovedByUserID },
		"unsafe public content":       func(g *LegacyCapstoneGraph) { g.Alumni.RepositoryURL = "http://example.com" },
		"invalid slug":                func(g *LegacyCapstoneGraph) { g.Alumni.Slug = "NOT a slug" },
		"publication before approval": func(g *LegacyCapstoneGraph) { g.Alumni.CreatedAt = g.Capstone.CreatedAt },
		"missing optimistic lock":     func(g *LegacyCapstoneGraph) { g.ExpectedEnrollmentUpdatedAt = time.Time{} },
	} {
		t.Run(name, func(t *testing.T) {
			g := legacyCapstoneFixture(t)
			mutate(&g)
			if g.Validate() == nil {
				t.Fatal("accepted invalid graph")
			}
		})
	}
}

func TestLegacyCapstoneApprovalDoesNotRequirePublicProfile(t *testing.T) {
	g := legacyCapstoneFixture(t)
	if err := g.Validate(); err != nil {
		t.Fatal(err)
	}
	g.Alumni = nil
	if err := g.Validate(); err != nil {
		t.Fatal(err)
	}
	g.Graduation = nil
	g.Capstone.Status = CapstoneStatusChangesRequested
	g.Capstone.Reviews[0].Decision = CapstoneReviewChangesRequested
	if err := g.Validate(); err != nil {
		t.Fatal(err)
	}
	g.Capstone.Reviews[0].Feedback = ""
	if g.Validate() == nil {
		t.Fatal("accepted missing revision feedback")
	}
	g.Capstone.Status = CapstoneStatusSubmitted
	g.Capstone.ReviewedAt = nil
	g.Capstone.Reviews = nil
	if err := g.Validate(); err != nil {
		t.Fatal(err)
	}
}
