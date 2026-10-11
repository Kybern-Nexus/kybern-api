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
	return PendingApplicationReview{Config: c, ReviewedAt: c.CutoverAt.Add(time.Minute), Decisions: []PendingApplicationDecision{{SourceTable: "cohort_applications", SourceID: uuid.NewString(), Disposition: "import", SourceCohortID: "1", CohortID: uuid.NewString(), CourseID: uuid.NewString(), UserID: uuid.NewString()}}}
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
