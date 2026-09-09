package v1import

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/identity"
)

func reviewConfig() IdentityReviewConfig {
	common := validConfig()
	common.Scope = IdentityScope
	common.SourceRows = 1
	ref := SourcePrincipalRef{Table: "users", ID: "1"}
	return IdentityReviewConfig{Config: common, Principals: []PrincipalReview{{Canonical: ref, Sources: []SourcePrincipalRef{ref}, RequirePasswordSetup: true}}}
}

func TestIdentityReviewPreviewStateAndTimestamps(t *testing.T) {
	c := reviewConfig()
	ref := c.Principals[0].Canonical
	email := " Person@Example.test "
	role := "admin"
	created := c.CutoverAt.Add(-time.Hour)
	accounts := map[SourcePrincipalRef]sourceAccount{ref: {ref: ref, email: &email, role: &role, createdAt: &created}}
	report := IdentityReviewReport{Reasons: map[string]int64{}}
	users := previewPrincipals(c, accounts, &report)
	if len(users) != 1 || users[0].Status != identity.UserStatusPending || users[0].EmailVerifiedAt != nil || users[0].NormalizedEmail != "person@example.test" || users[0].Email != "Person@Example.test" || report.VerificationRequired != 1 || report.PasswordSetupRequired != 1 {
		t.Fatalf("unverified preview=%+v", report)
	}
	c.Principals[0].AddressControl = &AddressControlReview{EvidenceRef: "review-1", VerifiedAt: c.CutoverAt}
	report = IdentityReviewReport{Reasons: map[string]int64{}}
	verified := previewPrincipals(c, accounts, &report)
	if len(verified) != 1 || verified[0].Status != identity.UserStatusActive || verified[0].ID != users[0].ID || !verified[0].CreatedAt.Equal(created) {
		t.Fatal("reviewed preview state mismatch")
	}
	account := accounts[ref]
	future := c.CutoverAt.Add(time.Second)
	account.createdAt = &future
	accounts[ref] = account
	report = IdentityReviewReport{Reasons: map[string]int64{}}
	if got := previewPrincipals(c, accounts, &report); len(got) != 0 || report.Reasons["invalid_timestamp"] != 1 {
		t.Fatal("future source timestamp accepted")
	}
}

func signReview(t *testing.T, config IdentityReviewConfig) VerifiedIdentityReview {
	t.Helper()
	public, private, _ := ed25519.GenerateKey(rand.Reader)
	raw, _ := json.Marshal(config)
	verified, err := VerifyIdentityReview(raw, ed25519.Sign(private, raw), public, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return verified
}

func TestIdentityReviewSignedContract(t *testing.T) {
	config := reviewConfig()
	_ = signReview(t, config)
	for _, change := range []func(*IdentityReviewConfig){
		func(c *IdentityReviewConfig) { c.Version = 2 }, func(c *IdentityReviewConfig) { c.Scope = Scope }, func(c *IdentityReviewConfig) { c.BatchSize = 1 },
		func(c *IdentityReviewConfig) { c.Principals[0].RequirePasswordSetup = false },
		func(c *IdentityReviewConfig) { c.Principals[0].CredentialSource = &c.Principals[0].Canonical },
		func(c *IdentityReviewConfig) {
			c.Principals[0].Sources = append(c.Principals[0].Sources, c.Principals[0].Canonical)
		},
		func(c *IdentityReviewConfig) { c.Principals[0].Canonical.ID = "missing" },
		func(c *IdentityReviewConfig) { c.SourceRows = 2 },
		func(c *IdentityReviewConfig) {
			c.Principals[0].AddressControl = &AddressControlReview{EvidenceRef: "proof", VerifiedAt: c.CutoverAt.Add(time.Second)}
		},
	} {
		c := reviewConfig()
		change(&c)
		if c.validateReview(time.Now()) == nil {
			t.Fatal("invalid review accepted")
		}
	}
	public, private, _ := ed25519.GenerateKey(rand.Reader)
	raw, _ := json.Marshal(config)
	for _, data := range []string{
		strings.Replace(string(raw), `"table":"users"`, `"table":"students","table":"users"`, 1),
		strings.Replace(string(raw), `"table":"users"`, `"TABLE":"users"`, 1),
		strings.Replace(string(raw), `"table":"users"`, `"table":"users","role":"admin"`, 1),
		string(raw) + " {}",
	} {
		if _, err := VerifyIdentityReview([]byte(data), ed25519.Sign(private, []byte(data)), public, time.Now()); err == nil {
			t.Fatal("ambiguous or unsupported signed JSON accepted")
		}
	}
	if _, err := VerifyIdentityReview(append(raw, ' '), ed25519.Sign(private, raw), public, time.Now()); err == nil {
		t.Fatal("tampered review accepted")
	}
	if uniqueFields([]byte(`{"nested":` + strings.Repeat("[", 20) + `0` + strings.Repeat("]", 20) + `}`)) {
		t.Fatal("unbounded nesting accepted")
	}
	secret := "private-password-hash"
	account := sourceAccount{email: &secret, encodedHash: &secret}
	if strings.Contains(fmt.Sprintf("%+v %#v", account, account), secret) {
		t.Fatal("source credentials exposed through formatting")
	}
}

func TestIdentityImportIntentBinding(t *testing.T) {
	c := reviewConfig()
	c.Version, c.BatchSize = 2, 100
	_ = signReview(t, c)
	initial := c.intentDigest()
	renewed := c
	renewed.ExpiresAt = c.ExpiresAt.Add(time.Hour)
	if renewed.intentDigest() != initial {
		t.Fatal("expiry renewal changed reviewed intent")
	}
	for _, mutate := range []func(*IdentityReviewConfig){
		func(v *IdentityReviewConfig) { v.BatchSize++ },
		func(v *IdentityReviewConfig) { v.ActorID = v.Namespace },
		func(v *IdentityReviewConfig) { v.CutoverAt = v.CutoverAt.Add(time.Second) },
		func(v *IdentityReviewConfig) { v.SourceSHA256 = strings.Repeat("f", 64) },
		func(v *IdentityReviewConfig) {
			v.Principals[0].AddressControl = &AddressControlReview{EvidenceRef: "new-proof", VerifiedAt: c.CutoverAt}
		},
	} {
		changed := c
		changed.Principals = append([]PrincipalReview(nil), c.Principals...)
		mutate(&changed)
		if changed.intentDigest() == initial {
			t.Fatal("changed review reused intent digest")
		}
	}
	for _, size := range []int{0, -1, 1001} {
		invalid := c
		invalid.BatchSize = size
		if invalid.validateReview(time.Now()) == nil {
			t.Fatal("invalid identity import batch size accepted")
		}
	}
}
