package v1import

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/google/uuid"
)

func roleConfig() IdentityRolesConfig {
	c := IdentityRolesConfig{IdentityReviewConfig: reviewConfig()}
	c.Version, c.BatchSize, c.Scope = 2, 1, IdentityRolesScope
	c.Assignments = []IdentityRoleReview{{Principal: c.Principals[0].Canonical, RoleID: uuid.NewString(), RoleKey: identity.PrivilegedRoleInstructor, ExpectedPermissions: []string{"academy.course.manage"}, EvidenceRef: "restricted-role-review-1", GrantedAt: c.CutoverAt}}
	return c
}
func signRoles(t *testing.T, c IdentityRolesConfig) VerifiedIdentityRoles {
	t.Helper()
	public, private, _ := ed25519.GenerateKey(rand.Reader)
	raw, _ := json.Marshal(c)
	result, err := VerifyIdentityRoles(raw, ed25519.Sign(private, raw), public, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return result
}
func TestIdentityRolesSignedIntent(t *testing.T) {
	c := roleConfig()
	signRoles(t, c)
	for _, mutate := range []func(*IdentityRolesConfig){
		func(v *IdentityRolesConfig) { v.Assignments = nil },
		func(v *IdentityRolesConfig) { v.Assignments[0].ExpectedPermissions = nil },
		func(v *IdentityRolesConfig) { v.Scope = IdentityScope }, func(v *IdentityRolesConfig) { v.Version = 1 }, func(v *IdentityRolesConfig) { v.BatchSize = 0 },
		func(v *IdentityRolesConfig) { v.Assignments[0].RoleKey = identity.StudentRoleKey }, func(v *IdentityRolesConfig) { v.Assignments[0].RoleKey = identity.PrivilegedRoleWorkforceMember },
		func(v *IdentityRolesConfig) { v.Assignments[0].Principal.ID = "missing" }, func(v *IdentityRolesConfig) { v.Assignments[0].EvidenceRef = "" }, func(v *IdentityRolesConfig) { v.Assignments[0].GrantedAt = v.CutoverAt.Add(time.Second) },
		func(v *IdentityRolesConfig) { v.Assignments = append(v.Assignments, v.Assignments[0]) }, func(v *IdentityRolesConfig) {
			v.Assignments[0].ExpectedPermissions = []string{"z.permission", "a.permission"}
		},
		func(v *IdentityRolesConfig) { v.ActorID = string(v.grant(v.Assignments[0]).Assignment.UserID) },
	} {
		v := roleConfig()
		mutate(&v)
		if v.validate(time.Now()) == nil {
			t.Fatal("invalid role approval accepted")
		}
	}
	renewed := c
	renewed.ExpiresAt = c.ExpiresAt.Add(time.Hour)
	if renewed.intentDigest() != c.intentDigest() {
		t.Fatal("expiry changed intent")
	}
	changed := c
	changed.Assignments = append([]IdentityRoleReview(nil), c.Assignments...)
	changed.Assignments[0].EvidenceRef = "new-evidence"
	if changed.intentDigest() == c.intentDigest() {
		t.Fatal("evidence absent from intent")
	}
	newRun := c
	newRun.RunID = uuid.NewString()
	if newRun.grant(c.Assignments[0]).Assignment.ID != c.grant(c.Assignments[0]).Assignment.ID {
		t.Fatal("unstable grant ID")
	}
	public, private, _ := ed25519.GenerateKey(rand.Reader)
	raw, _ := json.Marshal(c)
	for _, data := range []string{strings.Replace(string(raw), `"role_key":"academy.instructor"`, `"role_key":"academy.instructor","ROLE_KEY":"platform.admin"`, 1), strings.Replace(string(raw), `"evidence_ref":`, `"unknown":true,"evidence_ref":`, 1)} {
		if _, err := VerifyIdentityRoles([]byte(data), ed25519.Sign(private, []byte(data)), public, time.Now()); err == nil {
			t.Fatal("ambiguous signed role input accepted")
		}
	}
	if _, err := VerifyIdentityReview(raw, ed25519.Sign(private, raw), public, time.Now()); err == nil {
		t.Fatal("roles approval authorized accounts")
	}
	if _, err := VerifyIdentityRoles(append(raw, ' '), ed25519.Sign(private, raw), public, time.Now()); err == nil {
		t.Fatal("tampered approval accepted")
	}
}
