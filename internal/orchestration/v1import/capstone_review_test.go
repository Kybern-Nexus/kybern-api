package v1import

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/google/uuid"
)

func capstoneReviewFixture() CapstoneHistoryReview {
	c := CapstoneHistoryReview{Config: validConfig(), TargetSchemaVersion: AcademyApplyTargetVersion, ReviewedAt: time.Now().UTC().Add(-time.Minute)}
	c.Scope = CapstoneHistoryScope
	c.SourceRows = 1
	c.CutoverAt = time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	c.Capstones = []CapstoneDecision{{SourceID: "1", Disposition: "import", EvidenceRef: "history/submission-1", EnrollmentID: uuid.NewString(), ExpectedEnrollmentUpdatedAt: c.CutoverAt.Add(-time.Hour)}}
	return c
}

func TestCapstoneReviewSignaturesAndCompleteDecisions(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	verify := func(c CapstoneHistoryReview) error {
		raw, _ := json.Marshal(c)
		_, err := VerifyCapstoneHistory(raw, ed25519.Sign(priv, raw), pub, time.Now())
		return err
	}
	if err := verify(capstoneReviewFixture()); err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*CapstoneHistoryReview){
		"unknown version":              func(c *CapstoneHistoryReview) { c.Version = 3 },
		"wrong target schema":          func(c *CapstoneHistoryReview) { c.TargetSchemaVersion-- },
		"production destination":       func(c *CapstoneHistoryReview) { c.TargetDatabase = "kybern_v2" },
		"future cutover":               func(c *CapstoneHistoryReview) { c.CutoverAt = time.Now().Add(time.Hour) },
		"expired review":               func(c *CapstoneHistoryReview) { c.ExpiresAt = time.Now().Add(-time.Second) },
		"missing source coverage":      func(c *CapstoneHistoryReview) { c.SourceRows++ },
		"duplicate source decision":    func(c *CapstoneHistoryReview) { c.Capstones = append(c.Capstones, c.Capstones[0]); c.SourceRows++ },
		"invented historical approval": func(c *CapstoneHistoryReview) { c.Capstones[0].ReviewerUserID = uuid.NewString() },
		"hold with import fields": func(c *CapstoneHistoryReview) {
			c.Capstones[0].Disposition = "hold"
			c.Capstones[0].HoldReason = "approval_evidence_missing"
		},
		"unknown hold policy": func(c *CapstoneHistoryReview) {
			c.Capstones = []CapstoneDecision{{SourceID: "1", Disposition: "hold", HoldReason: "discard"}}
		},
		"missing review evidence": func(c *CapstoneHistoryReview) {
			at := c.CutoverAt.Add(-time.Minute)
			c.Capstones[0].ReviewAt = &at
			c.Capstones[0].ReviewerSourceTable = "users"
			c.Capstones[0].ReviewerSourceID = "1"
			c.Capstones[0].ReviewerUserID = uuid.NewString()
		},
		"publication without capstone": func(c *CapstoneHistoryReview) {
			c.Alumni = []CapstoneAlumniDecision{{SourceID: "1", Disposition: "publish", CapstoneSourceID: "2", EvidenceRef: "history/publication"}}
			c.SourceRows++
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := capstoneReviewFixture()
			mutate(&c)
			if verify(c) == nil {
				t.Fatal("accepted invalid review")
			}
		})
	}
	c := capstoneReviewFixture()
	raw, _ := json.Marshal(c)
	for _, b := range [][]byte{append(append([]byte{}, raw...), ' '), []byte(strings.Replace(string(raw), `"version":1`, `"version":1,"version":2`, 1)), []byte(strings.Replace(string(raw), `"version":1`, `"version":1,"unreviewed":true`, 1))} {
		sig := ed25519.Sign(priv, b)
		if len(b) == len(raw)+1 {
			sig = ed25519.Sign(priv, raw)
		}
		if _, err := VerifyCapstoneHistory(b, sig, pub, time.Now()); err == nil {
			t.Fatal("accepted substituted or ambiguous review")
		}
	}
	v, err := VerifyCapstoneHistory(raw, ed25519.Sign(priv, raw), pub, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	renewed := c
	renewed.ExpiresAt = renewed.ExpiresAt.Add(time.Hour)
	renewedRaw, _ := json.Marshal(renewed)
	renewedV, err := VerifyCapstoneHistory(renewedRaw, ed25519.Sign(priv, renewedRaw), pub, time.Now())
	if err != nil || renewedV.digest != v.digest {
		t.Fatal("renewal changed immutable intent", err)
	}
	renewed.Capstones = append([]CapstoneDecision{}, c.Capstones...)
	renewed.Capstones[0].EvidenceRef = "history/different-evidence"
	changedRaw, _ := json.Marshal(renewed)
	changed, err := VerifyCapstoneHistory(changedRaw, ed25519.Sign(priv, changedRaw), pub, time.Now())
	if err != nil || changed.digest == v.digest {
		t.Fatal("decision not bound to intent", err)
	}
	if _, err := RunCapstoneHistory(t.Context(), v, "", "", "apply"); err != ErrConfig {
		t.Fatal("v1 authorized writes", err)
	}
	if fmt.Sprintf("%+v", v) != "[REDACTED VERIFIED CAPSTONE HISTORY]" || fmt.Sprintf("%#v", c) != "[REDACTED CAPSTONE HISTORY REVIEW]" {
		t.Fatal("review formatting not redacted")
	}
}

func TestCapstoneProjectionPreservesHistoryAndReportsFallbacks(t *testing.T) {
	c := capstoneReviewFixture()
	c.SourceRows = 2
	d := c.Capstones[0]
	review := c.CutoverAt.Add(-10 * time.Minute)
	d.ReviewAt = &review
	d.ReviewerSourceTable = "users"
	d.ReviewerSourceID = "1"
	d.ReviewerUserID = uuid.NewString()
	d.ReviewEvidenceRef = "history/approval-1"
	str := func(v string) *string { return &v }
	created := review.Add(-time.Minute)
	published := review.Add(time.Minute)
	s := capstoneSourceRow{ID: str("1"), StudentID: str(uuid.NewString()), Title: str(" Old project "), Description: str(" Original description "), Repository: str("https://github.com/example/history"), Status: str("approved"), CreatedAt: &created}
	student := capstoneStudentRow{ID: s.StudentID, FirstName: str("Ada"), LastName: str("Graduate")}
	e := academy.Enrollment{ID: academy.EnrollmentID(d.EnrollmentID), UserID: academy.UserID(uuid.NewString()), CohortID: academy.CohortID(uuid.NewString()), CourseID: academy.CourseID(uuid.NewString())}
	a := capstoneAlumniRow{ID: str("1"), StudentID: s.StudentID, Slug: str("original-public-slug"), CohortName: str("Old label"), LinkedIn: str("http://unsafe.test"), CreatedAt: &published}
	p := CapstoneAlumniDecision{SourceID: "1", Disposition: "publish", CapstoneSourceID: "1", EvidenceRef: "history/publication"}
	rows := map[string]capstoneAlumniRow{"1": a}
	g, r, err := capstoneGraph(c, d, s, student, p, rows, e, "Cohort One", "DevOps")
	if err != nil || g.Validate() != nil || g.Alumni.DisplayName != "Ada Graduate" || g.Alumni.Slug != "original-public-slug" || g.Capstone.Title != "Old project" || !g.Graduation.ApprovedAt.Equal(review) || !g.Alumni.CreatedAt.Equal(published) || r.OptionalURLsCleared != 1 || r.CohortNamesCanonicalized != 1 {
		t.Fatalf("projection: %+v counts=%+v err=%v", g, r, err)
	}
	a.CreatedAt = nil
	rows["1"] = a
	if _, _, err := capstoneGraph(c, d, s, student, p, rows, e, "Cohort One", "DevOps"); err == nil {
		t.Fatal("silent date fallback")
	}
	p.UseCutoverForMissingCreatedAt = true
	g, r, err = capstoneGraph(c, d, s, student, p, rows, e, "Cohort One", "DevOps")
	if err != nil || r.TimestampFallbacks != 1 || !g.Alumni.CreatedAt.Equal(c.CutoverAt) {
		t.Fatal("explicit fallback not reported", err)
	}
	d.ReviewAt = nil
	if _, _, err := capstoneGraph(c, d, s, student, p, rows, e, "Cohort One", "DevOps"); err == nil {
		t.Fatal("invented missing approval")
	}
}
