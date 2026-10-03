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

func enrollmentReviewConfig() AcademyEnrollmentReview {
	b := validConfig()
	b.Scope = AcademyEnrollmentReviewScope
	b.SourceRows = 1
	b.CutoverAt = time.Now().UTC().Add(-time.Hour)
	return AcademyEnrollmentReview{Config: b, ReviewedAt: time.Now().UTC().Add(-time.Minute), Students: []AcademyEnrollmentDecision{{SourceID: uuid.NewString(), EvidenceRef: "migration/student-1", Disposition: "candidate", UserID: uuid.NewString(), CourseID: uuid.NewString(), Status: academy.EnrollmentStatusActive}}}
}

func TestEnrollmentReviewContract(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	verify := func(c AcademyEnrollmentReview) error {
		raw, _ := json.Marshal(c)
		_, e := VerifyAcademyEnrollmentReview(raw, ed25519.Sign(priv, raw), pub, time.Now())
		return e
	}
	if e := verify(enrollmentReviewConfig()); e != nil {
		t.Fatal(e)
	}
	for name, change := range map[string]func(*AcademyEnrollmentReview){
		"write version":         func(c *AcademyEnrollmentReview) { c.Version = 2 },
		"production target":     func(c *AcademyEnrollmentReview) { c.TargetDatabase = "kybern_v2" },
		"expiry":                func(c *AcademyEnrollmentReview) { c.ExpiresAt = time.Now().Add(-time.Second) },
		"historical decision":   func(c *AcademyEnrollmentReview) { c.ReviewedAt = c.CutoverAt },
		"no evidence":           func(c *AcademyEnrollmentReview) { c.Students[0].EvidenceRef = "" },
		"missing row":           func(c *AcademyEnrollmentReview) { c.Students = nil },
		"unsupported completed": func(c *AcademyEnrollmentReview) { c.Students[0].Status = academy.EnrollmentStatusCompleted },
		"duplicate source":      func(c *AcademyEnrollmentReview) { c.Students = append(c.Students, c.Students[0]); c.SourceRows = 2 },
		"duplicate destination": func(c *AcademyEnrollmentReview) {
			d := c.Students[0]
			d.SourceID = uuid.NewString()
			c.Students = append(c.Students, d)
			c.SourceRows = 2
		},
		"hold with destination": func(c *AcademyEnrollmentReview) {
			c.Students[0].Disposition = "hold"
			c.Students[0].HoldReason = "mapping_unresolved"
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := enrollmentReviewConfig()
			change(&c)
			if verify(c) == nil {
				t.Fatal("invalid review accepted")
			}
		})
	}
	c := enrollmentReviewConfig()
	c.Students[0] = AcademyEnrollmentDecision{SourceID: c.Students[0].SourceID, EvidenceRef: "migration/hold-1", Disposition: "hold", HoldReason: "lifecycle_evidence_pending"}
	if e := verify(c); e != nil {
		t.Fatal(e)
	}
	raw, _ := json.Marshal(c)
	for _, bad := range []string{string(raw) + " {}", strings.Replace(string(raw), `"version":1`, `"version":1,"VERSION":1`, 1), strings.Replace(string(raw), `"students":`, `"billing_reconciled":true,"students":`, 1)} {
		if _, e := VerifyAcademyEnrollmentReview([]byte(bad), ed25519.Sign(priv, []byte(bad)), pub, time.Now()); e == nil {
			t.Fatal("ambiguous or unknown input accepted")
		}
	}
	if _, e := VerifyAcademyEnrollmentReview(append(raw, ' '), ed25519.Sign(priv, raw), pub, time.Now()); e == nil {
		t.Fatal("tampered signature accepted")
	}
	if _, e := ValidateAcademyEnrollmentReview(t.Context(), VerifiedAcademyEnrollmentReview{}, "", ""); e != ErrConfig {
		t.Fatal(e)
	}
}

func TestEnrollmentCandidateSourcePolicy(t *testing.T) {
	c := enrollmentReviewConfig()
	d := c.Students[0]
	created := c.CutoverAt.Add(-time.Hour)
	for _, test := range []struct {
		source, lock string
		target       academy.EnrollmentStatus
		valid        bool
	}{
		{"active", "false", academy.EnrollmentStatusActive, true},
		{"active", "true", academy.EnrollmentStatusSuspended, true},
		{"active", "true", academy.EnrollmentStatusActive, false},
		{"suspended", "false", academy.EnrollmentStatusSuspended, true},
		{"disqualified", "true", academy.EnrollmentStatusDisqualified, true},
		{"probation", "false", academy.EnrollmentStatusActive, false},
		{"graduated", "false", academy.EnrollmentStatusCompleted, false},
		{"active", "", academy.EnrollmentStatusActive, false},
	} {
		s := enrollmentSourceStudent{CohortID: ptrString("1"), Status: ptrString(test.source), ManuallyLocked: ptrString(test.lock), CreatedAt: &created, cohortPresent: true}
		d.Status = test.target
		if enrollmentCandidateMatchesSource(s, d, c.CutoverAt) != test.valid {
			t.Fatalf("policy mismatch: %+v", test)
		}
	}
}
