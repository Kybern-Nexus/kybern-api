package v1import

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/workforce"
	"github.com/google/uuid"
)

func rosterConfig() WorkforceRosterReview {
	at := time.Now().UTC().Add(-time.Hour).Truncate(time.Microsecond)
	return WorkforceRosterReview{Version: 1, Scope: WorkforceRosterScope, RunID: uuid.NewString(), Namespace: uuid.NewString(), ActorID: uuid.NewString(), TargetDatabase: "kybern_rehearsal_roster", CutoverAt: at.Add(time.Minute), ExpiresAt: time.Now().Add(time.Hour), Members: []WorkforceMemberReview{{UserID: uuid.NewString(), EvidenceRef: "staff-review/001", Relationship: workforce.RelationshipEmployee, Status: workforce.MemberStatusActive, CreatedAt: at, StatusChangedAt: at, ActivatedAt: &at, Arms: []WorkforceArmReview{{Arm: workforce.BusinessArmAcademy, StartsAt: at, CreatedAt: at}}}}}
}

func TestWorkforceRosterContract(t *testing.T) {
	key, secret, _ := ed25519.GenerateKey(rand.Reader)
	verify := func(c WorkforceRosterReview) error {
		raw, _ := json.Marshal(c)
		_, err := VerifyWorkforceRoster(raw, ed25519.Sign(secret, raw), key, time.Now())
		return err
	}
	c := rosterConfig()
	if err := verify(c); err != nil {
		t.Fatal(err)
	}
	for _, status := range []workforce.MemberStatus{workforce.MemberStatusPending, workforce.MemberStatusSuspended, workforce.MemberStatusEnded} {
		c := rosterConfig()
		r := &c.Members[0]
		r.Status = status
		switch status {
		case workforce.MemberStatusPending:
			r.ActivatedAt = nil
		case workforce.MemberStatusSuspended:
			r.SuspendedAt = &c.CutoverAt
			r.StatusChangedAt = c.CutoverAt
		case workforce.MemberStatusEnded:
			r.EndedAt = &c.CutoverAt
			r.StatusChangedAt = c.CutoverAt
			r.Arms[0].EndedAt = &c.CutoverAt
		}
		if err := verify(c); err != nil {
			t.Fatalf("%s rejected: %v", status, err)
		}
	}
	for name, change := range map[string]func(*WorkforceRosterReview){
		"production":              func(c *WorkforceRosterReview) { c.TargetDatabase = "kybern_v2" },
		"future":                  func(c *WorkforceRosterReview) { c.CutoverAt = time.Now().Add(time.Minute) },
		"expired":                 func(c *WorkforceRosterReview) { c.ExpiresAt = time.Now() },
		"version":                 func(c *WorkforceRosterReview) { c.Version = 3 },
		"scope":                   func(c *WorkforceRosterReview) { c.Scope = IdentityScope },
		"empty":                   func(c *WorkforceRosterReview) { c.Members = nil },
		"duplicate user":          func(c *WorkforceRosterReview) { c.Members = append(c.Members, c.Members[0]) },
		"duplicate arm":           func(c *WorkforceRosterReview) { c.Members[0].Arms = append(c.Members[0].Arms, c.Members[0].Arms[0]) },
		"email evidence":          func(c *WorkforceRosterReview) { c.Members[0].EvidenceRef = "staff@example.test" },
		"role inference":          func(c *WorkforceRosterReview) { c.Members[0].Relationship = "instructor" },
		"activation absent":       func(c *WorkforceRosterReview) { c.Members[0].ActivatedAt = nil },
		"arm before relationship": func(c *WorkforceRosterReview) { c.Members[0].Arms[0].StartsAt = c.Members[0].CreatedAt.Add(-time.Hour) },
		"unclosed arm": func(c *WorkforceRosterReview) {
			r := &c.Members[0]
			r.Status = workforce.MemberStatusEnded
			r.EndedAt = &c.CutoverAt
			r.StatusChangedAt = c.CutoverAt
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := rosterConfig()
			change(&c)
			if verify(c) == nil {
				t.Fatal("accepted invalid roster")
			}
		})
	}
	raw, _ := json.Marshal(c)
	for _, bad := range []string{strings.Replace(string(raw), `"version":1`, `"version":1,"version":1`, 1), strings.Replace(string(raw), `"user_id":`, `"unexpected":true,"user_id":`, 1), string(raw) + " {}"} {
		if _, err := VerifyWorkforceRoster([]byte(bad), ed25519.Sign(secret, []byte(bad)), key, time.Now()); err == nil {
			t.Fatal("accepted ambiguous JSON")
		}
	}
	if _, err := VerifyWorkforceRoster(append(raw, ' '), ed25519.Sign(secret, raw), key, time.Now()); err == nil {
		t.Fatal("accepted tampered bytes")
	}
	if _, err := ValidateWorkforceRoster(t.Context(), VerifiedWorkforceRoster{}, ""); err != ErrConfig {
		t.Fatal(err)
	}
	m := c.member(c.Members[0])
	c.RunID = uuid.NewString()
	c.ExpiresAt = c.ExpiresAt.Add(time.Hour)
	if c.member(c.Members[0]).ID != m.ID {
		t.Fatal("renewal changed stable ID")
	}
}
