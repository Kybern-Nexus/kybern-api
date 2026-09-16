package v1import

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/google/uuid"
)

func catalogueConfig() AcademyCatalogueReview {
	b := validConfig()
	b.Scope = AcademyCatalogueScope
	b.SourceRows = 1
	b.CutoverAt = time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	at := b.CutoverAt.Add(-24 * time.Hour)
	fee := int64(50000000)
	enabled := false
	r := AcademyCohortReview{SourceID: "1", EvidenceRef: "review/cohort-1", Code: "cohort-1", Description: "Reviewed history", Capacity: 40, ApplicationsOpenAt: at.Add(time.Hour), ApplicationsCloseAt: at.Add(2 * time.Hour), StartsAt: at.Add(3 * time.Hour), EndsAt: b.CutoverAt.Add(time.Hour), StatusChangedAt: at.Add(3 * time.Hour), Course: AcademyCourseReview{LegacyKind: "devops", Code: "devops", Name: "DevOps", Description: "Reviewed course", TuitionAmountMinor: &fee, Installments: &AcademyInstallmentReview{Enabled: &enabled}, LeadInstructorID: uuid.NewString(), CurriculumAuthorID: uuid.NewString(), DefaultClassMinutes: 90, CreatedAt: at}}
	return AcademyCatalogueReview{Config: b, Cohorts: []AcademyCohortReview{r}}
}

func TestAcademyCatalogueSignatureAndBounds(t *testing.T) {
	key, secret, _ := ed25519.GenerateKey(rand.Reader)
	verify := func(c AcademyCatalogueReview) error {
		raw, _ := json.Marshal(c)
		_, err := VerifyAcademyCatalogue(raw, ed25519.Sign(secret, raw), key, time.Now())
		return err
	}
	c := catalogueConfig()
	if err := verify(c); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*AcademyCatalogueReview){
		"v2": func(c *AcademyCatalogueReview) { c.Version = 2 }, "scope": func(c *AcademyCatalogueReview) { c.Scope = Scope }, "target": func(c *AcademyCatalogueReview) { c.TargetDatabase = "kybern_v2" }, "expiry": func(c *AcademyCatalogueReview) { c.ExpiresAt = time.Now() }, "fee absent": func(c *AcademyCatalogueReview) { c.Cohorts[0].Course.TuitionAmountMinor = nil }, "terms absent": func(c *AcademyCatalogueReview) { c.Cohorts[0].Course.Installments = nil }, "enable absent": func(c *AcademyCatalogueReview) { c.Cohorts[0].Course.Installments.Enabled = nil }, "owner": func(c *AcademyCatalogueReview) { c.Cohorts[0].Course.LeadInstructorID = "unknown" }, "duplicate": func(c *AcademyCatalogueReview) { c.Cohorts = append(c.Cohorts, c.Cohorts[0]); c.SourceRows = 2 }, "duration": func(c *AcademyCatalogueReview) { c.Cohorts[0].Course.DefaultClassMinutes = 721 },
	} {
		t.Run(name, func(t *testing.T) {
			c := catalogueConfig()
			change(&c)
			if verify(c) == nil {
				t.Fatal("invalid approval accepted")
			}
		})
	}
	raw, _ := json.Marshal(c)
	for _, bad := range []string{string(raw) + " {}", strings.Replace(string(raw), `"version":1`, `"version":1,"version":1`, 1), strings.Replace(string(raw), `"source_id":`, `"grant_access":true,"source_id":`, 1)} {
		if _, err := VerifyAcademyCatalogue([]byte(bad), ed25519.Sign(secret, []byte(bad)), key, time.Now()); err == nil {
			t.Fatal("ambiguous JSON accepted")
		}
	}
	if _, err := VerifyAcademyCatalogue(append(raw, ' '), ed25519.Sign(secret, raw), key, time.Now()); err == nil {
		t.Fatal("tampering accepted")
	}
	if _, err := ValidateAcademyCatalogue(t.Context(), VerifiedAcademyCatalogue{}, "", ""); err != ErrConfig {
		t.Fatal(err)
	}
}

func TestAcademyCatalogueSourceModels(t *testing.T) {
	c := catalogueConfig()
	r := c.Cohorts[0]
	created := r.Course.CreatedAt
	id, name, status := "1", " Cohort One ", "active"
	s := legacyCohort{ID: &id, Name: &name, Status: &status, CreatedAt: &created}
	p, err := c.candidate(r, s)
	if err != nil || p.cohort.Name != "Cohort One" || p.course.Status != academy.CourseStatusDraft {
		t.Fatalf("candidate: %+v %v", p, err)
	}
	first := p.course.ID
	c.RunID = uuid.NewString()
	p, _ = c.candidate(r, s)
	if p.course.ID != first {
		t.Fatal("unstable identity")
	}
	status = "onboarding"
	r.ApplicationsOpenAt = c.CutoverAt.Add(time.Hour)
	r.ApplicationsCloseAt = c.CutoverAt.Add(2 * time.Hour)
	r.StartsAt = c.CutoverAt.Add(3 * time.Hour)
	r.EndsAt = c.CutoverAt.Add(4 * time.Hour)
	r.StatusChangedAt = created
	p, err = c.candidate(r, s)
	if err != nil || p.cohort.Status != academy.CohortStatusDraft {
		t.Fatal(err)
	}
	r.ApplicationsOpenAt = c.CutoverAt.Add(-time.Hour)
	r.StatusChangedAt = r.ApplicationsOpenAt
	p, err = c.candidate(r, s)
	if err != nil || p.cohort.Status != academy.CohortStatusAcceptingApplications {
		t.Fatal(err)
	}
	r.ApplicationsCloseAt = c.CutoverAt
	r.StatusChangedAt = c.CutoverAt
	p, err = c.candidate(r, s)
	if err != nil || p.cohort.Status != academy.CohortStatusApplicationsClosed {
		t.Fatal(err)
	}
	status = "graduated"
	r = c.Cohorts[0]
	r.CompletedAt = &c.CutoverAt
	r.StatusChangedAt = c.CutoverAt
	p, err = c.candidate(r, s)
	if err != nil || p.cohort.Status != academy.CohortStatusCompleted {
		t.Fatal(err)
	}
	r.Capacity = 0
	if _, err = c.candidate(r, s); err == nil {
		t.Fatal("invalid capacity accepted")
	}
}

func TestAcademyCatalogueRejectsInvalidModelInputs(t *testing.T) {
	for name, change := range map[string]func(*AcademyCohortReview){
		"negative tuition":              func(r *AcademyCohortReview) { *r.Course.TuitionAmountMinor = -1 },
		"disabled terms with balance":   func(r *AcademyCohortReview) { r.Course.Installments.Count = 2 },
		"enabled terms without deposit": func(r *AcademyCohortReview) { *r.Course.Installments.Enabled = true },
		"invalid schedule":              func(r *AcademyCohortReview) { r.ApplicationsCloseAt = r.ApplicationsOpenAt },
		"status before start":           func(r *AcademyCohortReview) { r.StatusChangedAt = r.StartsAt.Add(-time.Second) },
		"course before cohort":          func(r *AcademyCohortReview) { r.Course.CreatedAt = r.Course.CreatedAt.Add(-time.Second) },
	} {
		t.Run(name, func(t *testing.T) {
			c := catalogueConfig()
			r := c.Cohorts[0]
			created := r.Course.CreatedAt
			id, name, status := "1", "Cohort", "active"
			change(&r)
			if _, err := c.candidate(r, legacyCohort{ID: &id, Name: &name, Status: &status, CreatedAt: &created}); err == nil {
				t.Fatal("invalid model accepted")
			}
		})
	}
}
