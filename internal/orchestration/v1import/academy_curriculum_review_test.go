package v1import

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func curriculumReviewConfig() AcademyCurriculumReview {
	yes := true
	return AcademyCurriculumReview{Version: 1, Scope: "academy_curriculum_review", ApprovalKind: "migration_time", ApprovedAt: time.Now().UTC().Add(-time.Minute), Catalogue: catalogueConfig(), CurriculumRows: 1, CurriculumSHA256: strings.Repeat("a", 64), Approvals: []AcademyCurriculumApproval{{SourceID: "1", EvidenceRef: "migration/review-1", AuthorAssignmentRole: "assistant", ConfirmInstructorAssignments: &yes, ApproveCurriculum: &yes}}}
}

func TestAcademyCurriculumReviewSignatures(t *testing.T) {
	key, secret, _ := ed25519.GenerateKey(rand.Reader)
	verify := func(c AcademyCurriculumReview) error {
		raw, _ := json.Marshal(c)
		_, err := VerifyAcademyCurriculumReview(raw, ed25519.Sign(secret, raw), key, time.Now())
		return err
	}
	if err := verify(curriculumReviewConfig()); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*AcademyCurriculumReview){
		"historical":     func(c *AcademyCurriculumReview) { c.ApprovalKind = "historical" },
		"future":         func(c *AcademyCurriculumReview) { c.ApprovedAt = time.Now().Add(time.Hour) },
		"before cutover": func(c *AcademyCurriculumReview) { c.ApprovedAt = c.Catalogue.CutoverAt },
		"missing assent": func(c *AcademyCurriculumReview) { c.Approvals[0].ApproveCurriculum = nil },
		"not assigned":   func(c *AcademyCurriculumReview) { no := false; c.Approvals[0].ConfirmInstructorAssignments = &no },
		"role ambiguity": func(c *AcademyCurriculumReview) { c.Approvals[0].AuthorAssignmentRole = "lead" },
		"self review": func(c *AcademyCurriculumReview) {
			c.Catalogue.Cohorts[0].Course.CurriculumAuthorID = c.Catalogue.ActorID
		},
		"missing cohort":      func(c *AcademyCurriculumReview) { c.Approvals = nil },
		"extra cohort":        func(c *AcademyCurriculumReview) { c.Approvals = append(c.Approvals, c.Approvals[0]) },
		"bad hash":            func(c *AcademyCurriculumReview) { c.CurriculumSHA256 = "wrong" },
		"bad source count":    func(c *AcademyCurriculumReview) { c.CurriculumRows = 0 },
		"wrong scope":         func(c *AcademyCurriculumReview) { c.Scope = "academy_catalogue" },
		"unsupported version": func(c *AcademyCurriculumReview) { c.Version = 4 },
	} {
		t.Run(name, func(t *testing.T) {
			c := curriculumReviewConfig()
			change(&c)
			if verify(c) == nil {
				t.Fatal("accepted invalid review")
			}
		})
	}
	raw, _ := json.Marshal(curriculumReviewConfig())
	for _, bad := range []string{string(raw) + " {}", strings.Replace(string(raw), `"version":1`, `"version":1,"version":1`, 1), strings.Replace(string(raw), `"approval_kind":`, `"assigned_at":"1999-01-01T00:00:00Z","approval_kind":`, 1)} {
		if _, err := VerifyAcademyCurriculumReview([]byte(bad), ed25519.Sign(secret, []byte(bad)), key, time.Now()); err == nil {
			t.Fatal("ambiguous/unknown JSON accepted")
		}
	}
	if _, err := VerifyAcademyCurriculumReview(append(raw, ' '), ed25519.Sign(secret, raw), key, time.Now()); err == nil {
		t.Fatal("tamper accepted")
	}
	if _, err := ValidateAcademyCurriculumReview(t.Context(), VerifiedAcademyCurriculumReview{}, "", ""); err != ErrConfig {
		t.Fatal(err)
	}
}
