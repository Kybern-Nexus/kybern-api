package v1import

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func studentAccessConfig(g VerifiedAcademyApplyApproval) StudentAccessApproval {
	c := StudentAccessApproval{Config: g.config.Config, ReviewedAt: time.Now().Add(-time.Microsecond), ApplyApprovalSHA256: g.reviewSHA256, RoleID: uuid.NewString(), ExpectedPermissions: []string{}}
	c.Scope = StudentAccessScope
	c.RunID = uuid.NewString()
	for _, s := range g.intent.config.Students {
		if s.Disposition == "propose_write" {
			c.Students = append(c.Students, StudentAccessDecision{s.SourceStudentID, "grant"})
		}
	}
	return c
}

func TestStudentAccessApprovalContract(t *testing.T) {
	v, _, _, priv := financialProjectionSignedFixture(t, "partial", nil)
	pub := priv.Public().(ed25519.PublicKey)
	raw, _ := json.Marshal(academyApplyConfig(v))
	g, err := VerifyAcademyApplyApproval(raw, ed25519.Sign(priv, raw), pub, v, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	c := studentAccessConfig(g)
	verify := func(c StudentAccessApproval) error {
		raw, _ := json.Marshal(c)
		_, e := VerifyStudentAccess(raw, ed25519.Sign(priv, raw), pub, g, time.Now())
		return e
	}
	if verify(c) != nil {
		t.Fatal("valid approval rejected")
	}
	for name, change := range map[string]func(*StudentAccessApproval){
		"scope":           func(c *StudentAccessApproval) { c.Scope = AcademyApplyApprovalScope },
		"same run":        func(c *StudentAccessApproval) { c.RunID = g.config.RunID },
		"binding":         func(c *StudentAccessApproval) { c.ApplyApprovalSHA256 = strings.Repeat("a", 64) },
		"role":            func(c *StudentAccessApproval) { c.RoleID = "student" },
		"actor":           func(c *StudentAccessApproval) { c.ActorID = uuid.NewString() },
		"namespace":       func(c *StudentAccessApproval) { c.Namespace = uuid.NewString() },
		"missing":         func(c *StudentAccessApproval) { c.Students = nil },
		"duplicate":       func(c *StudentAccessApproval) { c.Students = append(c.Students, c.Students[0]) },
		"unreviewed":      func(c *StudentAccessApproval) { c.Students[0].SourceStudentID = uuid.NewString() },
		"automatic":       func(c *StudentAccessApproval) { c.Students[0].Disposition = "auto" },
		"permissions":     func(c *StudentAccessApproval) { c.ExpectedPermissions = []string{"z", "a"} },
		"nil permissions": func(c *StudentAccessApproval) { c.ExpectedPermissions = nil },
		"expired":         func(c *StudentAccessApproval) { c.ExpiresAt = time.Now().Add(-time.Second) },
		"outlives":        func(c *StudentAccessApproval) { c.ExpiresAt = g.config.ExpiresAt.Add(time.Hour) },
		"future":          func(c *StudentAccessApproval) { c.ReviewedAt = time.Now().Add(time.Hour) },
	} {
		t.Run(name, func(t *testing.T) {
			bad := c
			bad.Students = append([]StudentAccessDecision(nil), c.Students...)
			change(&bad)
			if verify(bad) != ErrConfig {
				t.Fatal("unsafe access accepted")
			}
		})
	}
	raw, _ = json.Marshal(c)
	for _, bad := range []string{string(raw) + ` {}`, strings.Replace(string(raw), `"role_id":`, `"unknown":true,"role_id":`, 1)} {
		if _, e := VerifyStudentAccess([]byte(bad), ed25519.Sign(priv, []byte(bad)), pub, g, time.Now()); e != ErrConfig {
			t.Fatal("ambiguous artifact accepted")
		}
	}
	otherPub, otherPriv, _ := ed25519.GenerateKey(rand.Reader)
	if _, e := VerifyStudentAccess(raw, ed25519.Sign(otherPriv, raw), otherPub, g, time.Now()); e != ErrConfig {
		t.Fatal("different trust root accepted")
	}
	approved, e := VerifyStudentAccess(raw, ed25519.Sign(priv, raw), pub, g, time.Now())
	if e != nil {
		t.Fatal(e)
	}
	for _, value := range []any{c, approved} {
		if strings.Contains(fmt.Sprintf("%+v", value), c.ActorID) {
			t.Fatal("approval leaked")
		}
	}
	r, e := ApplyStudentAccess(context.Background(), VerifiedStudentAccess{}, "invalid-source", "invalid-target")
	if e != ErrConfig || r.TargetWritten || r.Status != "blocked" {
		t.Fatal("unverified access connected")
	}
}
