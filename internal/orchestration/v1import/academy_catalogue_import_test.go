package v1import

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
)

func TestAcademyCatalogueApplyRequiresSeparateSignature(t *testing.T) {
	key, secret, _ := ed25519.GenerateKey(rand.Reader)
	for _, version := range []int{1, 2, 3} {
		c := curriculumReviewConfig()
		c.Version = version
		raw, _ := json.Marshal(c)
		v, e := VerifyAcademyCurriculumReview(raw, ed25519.Sign(secret, raw), key, time.Now())
		if e != nil {
			t.Fatal(e)
		}
		if version != 3 {
			if _, e = ApplyAcademyCatalogue(t.Context(), v, "", ""); e != ErrConfig {
				t.Fatalf("v%d authorized: %v", version, e)
			}
		}
	}
	if _, e := ApplyAcademyCatalogue(t.Context(), VerifiedAcademyCurriculumReview{}, "", ""); e != ErrConfig {
		t.Fatal(e)
	}
}

func TestAcademyCatalogueImportCandidatePreservesContentDates(t *testing.T) {
	c := curriculumReviewConfig()
	c.Version = 3
	id, name, status := "1", " Legacy cohort ", "active"
	s := legacyCohort{ID: &id, Name: &name, Status: &status, CreatedAt: &c.Catalogue.Cohorts[0].Course.CreatedAt}
	p, e := c.Catalogue.candidate(c.Catalogue.Cohorts[0], s)
	if e != nil {
		t.Fatal(e)
	}
	position, title, materials := "1", " Week ", `[{"title":" Guide ","url":"https://example.test/guide"}]`
	w := legacyCurriculumWeek{ID: &id, CohortID: &id, Position: &position, Title: &title, Materials: &materials}
	got, e := c.importCandidate(p, []legacyCurriculumWeek{w})
	if e != nil {
		t.Fatal(e)
	}
	g := got.graph
	if g.Validate() != nil || g.Course.Status != academy.CourseStatusPublished || len(g.Assignments) != 2 || g.Assignments[1].Role != academy.CourseInstructorRoleAssistant || g.Content.Weeks[0].Title != "Week" || g.Content.Weeks[0].Materials[0].Title != "Guide" || !g.Content.Weeks[0].CreatedAt.Equal(*s.CreatedAt) || !g.Content.Weeks[0].UpdatedAt.Equal(*s.CreatedAt) || !g.Review.DecidedAt.Equal(c.ApprovedAt.Truncate(time.Microsecond)) {
		t.Fatalf("invalid graph %+v", g)
	}
	again, e := c.importCandidate(p, []legacyCurriculumWeek{w})
	if e != nil || again.graph.Content.Weeks[0].ID != g.Content.Weeks[0].ID {
		t.Fatal("unstable mapping")
	}
	g.Assignments[1].AssignedByUserID = g.Version.CreatedByUserID
	if g.Validate() == nil {
		t.Fatal("accepted unrelated assignment authority")
	}
	g = again.graph
	g.Review.Decision = academy.CurriculumReviewDecisionChangesRequested
	if g.Validate() == nil {
		t.Fatal("accepted unapproved content")
	}
}
