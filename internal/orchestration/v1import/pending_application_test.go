package v1import

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/google/uuid"
	"strings"
	"testing"
	"time"
)

func pendingReviewFixture() PendingApplicationReview {
	c := validConfig()
	c.Scope = PendingApplicationScope
	c.CutoverAt = time.Now().Add(-time.Hour).UTC().Truncate(time.Microsecond)
	c.SourceRows = 1
	return PendingApplicationReview{Config: c, TargetSchemaVersion: AcademyApplyTargetVersion, ReviewedAt: c.CutoverAt.Add(time.Minute), Decisions: []PendingApplicationDecision{{SourceTable: "cohort_applications", SourceID: uuid.NewString(), Disposition: "import", SourceCohortID: "1", CohortID: uuid.NewString(), CourseID: uuid.NewString(), UserID: uuid.NewString()}}}
}
func TestPendingApplicationReviewTrust(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	c := pendingReviewFixture()
	verify := func(c PendingApplicationReview) error {
		raw, _ := json.Marshal(c)
		_, e := VerifyPendingApplications(raw, ed25519.Sign(priv, raw), pub, time.Now())
		return e
	}
	if verify(c) != nil {
		t.Fatal("valid review rejected")
	}
	for _, mutate := range []func(*PendingApplicationReview){func(c *PendingApplicationReview) { c.Scope = Scope }, func(c *PendingApplicationReview) { c.BatchSize = 1 }, func(c *PendingApplicationReview) { c.TargetDatabase = "kybern_v2" }, func(c *PendingApplicationReview) { c.Decisions[0].Disposition = "paid" }, func(c *PendingApplicationReview) { c.CutoverAt = time.Now().Add(time.Hour) }, func(c *PendingApplicationReview) { c.Decisions = append(c.Decisions, c.Decisions[0]); c.SourceRows = 2 }} {
		v := pendingReviewFixture()
		mutate(&v)
		if verify(v) == nil {
			t.Fatal("invalid review accepted")
		}
	}
	raw, _ := json.Marshal(c)
	sig := ed25519.Sign(priv, raw)
	raw = append(raw, ' ')
	if _, e := VerifyPendingApplications(raw, sig, pub, time.Now()); e == nil {
		t.Fatal("tampering accepted")
	}
	for _, v := range []any{c, VerifiedPendingApplications{config: c}} {
		if out := fmt.Sprintf("%+v", v); strings.Contains(out, c.Decisions[0].UserID) {
			t.Fatal("review disclosed IDs")
		}
	}
}

func TestPendingApplicationProjection(t *testing.T) {
	c := pendingReviewFixture()
	d := c.Decisions[0]
	str := func(v string) *string { return &v }
	at := c.CutoverAt.Add(-24 * time.Hour)
	f := pendingFields{"id": str(d.SourceID), "email": str("private@example.test"), "first_name": str(" Ada "), "last_name": str("Test"), "created_at": str(at.Format(time.RFC3339Nano)), "has_laptop": str("true")}
	s := pendingSource{rows: map[string]pendingFields{d.SourceTable + ":" + d.SourceID: f}, paidEmails: map[string]bool{}, paidReferences: map[string]bool{}}
	g, _, err := pendingGraph(c, d, s)
	if err != nil || g.Application.Status != academy.ApplicationStatusExpired || !g.Application.ExpiredAt.Equal(c.CutoverAt) || g.Profile.FirstName != "Ada" || g.Profile.HasLaptop == nil || !*g.Profile.HasLaptop {
		t.Fatal("expired projection", err)
	}
	s.paidEmails["private@example.test"] = true
	if _, _, e := pendingGraph(c, d, s); e == nil {
		t.Fatal("paid accepted")
	}
	delete(s.paidEmails, "private@example.test")
	f["reference"] = str("private-payment")
	s.paidReferences["private-payment"] = true
	if _, _, e := pendingGraph(c, d, s); e == nil {
		t.Fatal("payment reference accepted")
	}
	delete(s.paidReferences, "private-payment")
	f["has_laptop"] = str("unknown")
	if _, _, e := pendingGraph(c, d, s); e == nil {
		t.Fatal("unknown boolean accepted")
	}
	d.SourceTable = "waitlist"
	d.FirstName = "Ada"
	d.LastName = "Test"
	f = pendingFields{"id": str(d.SourceID), "email": str("private@example.test"), "name": str("Ada Test"), "joined_at": str(at.Format(time.RFC3339Nano))}
	s.rows = map[string]pendingFields{d.SourceTable + ":" + d.SourceID: f}
	g, _, err = pendingGraph(c, d, s)
	if err != nil || g.Application.Status != academy.ApplicationStatusDraft || !g.Application.UpdatedAt.Equal(at) || g.Profile.HasLaptop != nil {
		t.Fatal("draft projection", err)
	}
	d.LastName = "Invented"
	if _, _, e := pendingGraph(c, d, s); e == nil {
		t.Fatal("invented name accepted")
	}
	for _, v := range []string{"", "0.1", "-0", "NaN", "0.", "1", "NULL"} {
		if zeroPendingMoney(v) {
			t.Fatal("nonzero/malformed money", v)
		}
	}
	for _, v := range []string{"0", "0.00", "000.000"} {
		if !zeroPendingMoney(v) {
			t.Fatal("valid zero", v)
		}
	}
}

func TestApplicantIdentityReviewTrustAndGrouping(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	base := validConfig()
	base.Scope = ApplicantIdentityScope
	base.CutoverAt = time.Now().Add(-time.Hour).UTC().Truncate(time.Microsecond)
	base.SourceRows = 2
	ref1 := ApplicantSourceRef{Table: "waitlist", ID: uuid.NewString()}
	ref2 := ApplicantSourceRef{Table: "cohort_applications", ID: uuid.NewString()}
	review := ApplicantIdentityReview{Config: base, TargetSchemaVersion: AcademyApplyTargetVersion, ReviewedAt: base.CutoverAt.Add(time.Minute), Groups: []ApplicantIdentityGroup{{Disposition: "create_pending", Canonical: &ref1, Sources: []ApplicantSourceRef{ref1, ref2}, EvidenceRef: "evidence/applicant-review.csv-row-1"}}}
	verify := func(x ApplicantIdentityReview) error {
		raw, e := json.Marshal(x)
		if e != nil {
			return e
		}
		_, e = VerifyApplicantIdentities(raw, ed25519.Sign(priv, raw), pub, time.Now())
		return e
	}
	if err := verify(review); err != nil {
		t.Fatalf("valid signed review rejected: %v", err)
	}
	for name, mutate := range map[string]func(*ApplicantIdentityReview){
		"unscoped":         func(x *ApplicantIdentityReview) { x.Scope = Scope },
		"schema":           func(x *ApplicantIdentityReview) { x.TargetSchemaVersion-- },
		"duplicate-source": func(x *ApplicantIdentityReview) { x.Groups = append(x.Groups, x.Groups[0]); x.SourceRows = 4 },
		"canonical-not-member": func(x *ApplicantIdentityReview) {
			x.Groups[0].Canonical = &ApplicantSourceRef{Table: "waitlist", ID: uuid.NewString()}
		},
		"held-with-canonical": func(x *ApplicantIdentityReview) {
			x.Groups[0].Disposition = "hold"
			x.Groups[0].HoldReason = "review_required"
		},
		"bad-evidence": func(x *ApplicantIdentityReview) { x.Groups[0].EvidenceRef = "evidence with spaces" },
	} {
		t.Run(name, func(t *testing.T) {
			candidate := review
			candidate.Groups = append([]ApplicantIdentityGroup(nil), review.Groups...)
			candidate.Groups[0].Sources = append([]ApplicantSourceRef(nil), review.Groups[0].Sources...)
			mutate(&candidate)
			if verify(candidate) == nil {
				t.Fatal("invalid review accepted")
			}
		})
	}
	str := func(s string) *string { return &s }
	rows := pendingSource{rows: map[string]pendingFields{
		ref1.key(): {"id": str(ref1.ID), "email": str("Applicant@example.test"), "name": str("Applicant One"), "joined_at": str(base.CutoverAt.Add(-time.Hour).Format(time.RFC3339Nano))},
		ref2.key(): {"id": str(ref2.ID), "email": str("applicant@example.test"), "payment_status": str("Pending"), "created_at": str(base.CutoverAt.Add(-time.Hour).Format(time.RFC3339Nano))},
	}, accounts: map[string][]SourcePrincipalRef{}, paidEmails: map[string]bool{}, paidReferences: map[string]bool{}, paidWaitlist: map[string]bool{}}
	prepared, err := prepareApplicantIdentities(review, rows)
	if err != nil || len(prepared) != 1 || prepared[0].email != "applicant@example.test" {
		t.Fatalf("normalized explicit identity group rejected: %+v %v", prepared, err)
	}
	missing := pendingSource{rows: map[string]pendingFields{ref1.key(): rows.rows[ref1.key()]}, accounts: map[string][]SourcePrincipalRef{}, paidEmails: map[string]bool{}, paidReferences: map[string]bool{}, paidWaitlist: map[string]bool{}}
	if _, err := prepareApplicantIdentities(review, missing); err == nil {
		t.Fatal("signed review referencing a missing source row accepted")
	}
	rows.accounts["applicant@example.test"] = []SourcePrincipalRef{{Table: "users", ID: "existing"}}
	if _, err := prepareApplicantIdentities(review, rows); err == nil {
		t.Fatal("existing source account adopted")
	}
	delete(rows.accounts, "applicant@example.test")
	rows.paidEmails["applicant@example.test"] = true
	if _, err := prepareApplicantIdentities(review, rows); err == nil {
		t.Fatal("paid applicant imported")
	}
}
