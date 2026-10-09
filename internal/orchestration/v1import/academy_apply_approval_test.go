package v1import

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func academyApplyConfig(v VerifiedFinancialWriteIntent) AcademyApplyApproval {
	c := AcademyApplyApproval{Config: v.config.Config, ReviewedAt: time.Now().Add(-time.Microsecond), IntentSHA256: v.reviewSHA256, Transformation: AcademyApplyTransformation, TargetSchemaVersion: AcademyApplyTargetVersion}
	c.Scope = AcademyApplyApprovalScope
	return c
}

func TestAcademyApplyApprovalContract(t *testing.T) {
	v, _, _, priv := financialProjectionSignedFixture(t, "partial", nil)
	pub := priv.Public().(ed25519.PublicKey)
	c := academyApplyConfig(v)
	verify := func(c AcademyApplyApproval) error {
		raw, _ := json.Marshal(c)
		_, err := VerifyAcademyApplyApproval(raw, ed25519.Sign(priv, raw), pub, v, time.Now())
		return err
	}
	if err := verify(c); err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*AcademyApplyApproval){
		"proposal scope":  func(c *AcademyApplyApproval) { c.Scope = FinancialWriteIntentScope },
		"unknown version": func(c *AcademyApplyApproval) { c.Version = 2 },
		"batching":        func(c *AcademyApplyApproval) { c.BatchSize = 1 },
		"wrong intent":    func(c *AcademyApplyApproval) { c.IntentSHA256 = strings.Repeat("a", 64) },
		"wrong actor":     func(c *AcademyApplyApproval) { c.ActorID = uuid.NewString() },
		"wrong run":       func(c *AcademyApplyApproval) { c.RunID = uuid.NewString() },
		"wrong namespace": func(c *AcademyApplyApproval) { c.Namespace = uuid.NewString() },
		"wrong target":    func(c *AcademyApplyApproval) { c.TargetDatabase = "kybern_rehearsal_other" },
		"wrong source":    func(c *AcademyApplyApproval) { c.SourceDatabase = "other_v1" },
		"wrong cutoff":    func(c *AcademyApplyApproval) { c.CutoverAt = c.CutoverAt.Add(time.Second) },
		"wrong transform": func(c *AcademyApplyApproval) { c.Transformation = "future_projection" },
		"wrong schema":    func(c *AcademyApplyApproval) { c.TargetSchemaVersion = 43 },
		"early review":    func(c *AcademyApplyApproval) { c.ReviewedAt = v.config.ReviewedAt.Add(-time.Second) },
		"future review":   func(c *AcademyApplyApproval) { c.ReviewedAt = time.Now().Add(time.Hour) },
		"expired":         func(c *AcademyApplyApproval) { c.ExpiresAt = time.Now().Add(-time.Second) },
		"outlives intent": func(c *AcademyApplyApproval) { c.ExpiresAt = v.config.ExpiresAt.Add(time.Second) },
	} {
		t.Run(name, func(t *testing.T) {
			bad := c
			change(&bad)
			if verify(bad) != ErrConfig {
				t.Fatal("mismatched approval accepted")
			}
		})
	}
	raw, _ := json.Marshal(c)
	for _, bad := range []string{string(raw) + " ", string(raw) + ` {}`, strings.Replace(string(raw), `"intent_sha256":`, `"INTENT_SHA256":`, 1), strings.Replace(string(raw), `"intent_sha256":`, `"unknown":true,"intent_sha256":`, 1)} {
		sig := ed25519.Sign(priv, []byte(bad))
		if bad == string(raw)+" " {
			sig = ed25519.Sign(priv, raw)
		}
		if _, err := VerifyAcademyApplyApproval([]byte(bad), sig, pub, v, time.Now()); err != ErrConfig {
			t.Fatal("ambiguous/substituted approval accepted")
		}
	}
	otherPub, otherPriv, _ := ed25519.GenerateKey(rand.Reader)
	if _, err := VerifyAcademyApplyApproval(raw, ed25519.Sign(otherPriv, raw), otherPub, v, time.Now()); err != ErrConfig {
		t.Fatal("different trust root accepted")
	}
	intentRaw, _ := json.Marshal(v.config)
	if _, err := VerifyAcademyApplyApproval(intentRaw, ed25519.Sign(priv, intentRaw), pub, v, time.Now()); err != ErrConfig {
		t.Fatal("proposal promoted to apply")
	}
	newBytes := append(intentRaw, ' ')
	renewed, err := VerifyFinancialWriteIntent(newBytes, ed25519.Sign(priv, newBytes), pub, v.enrollment, v.plan, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyAcademyApplyApproval(raw, ed25519.Sign(priv, raw), pub, renewed, time.Now()); err != ErrConfig {
		t.Fatal("intent substitution not bound")
	}
	approved, err := VerifyAcademyApplyApproval(raw, ed25519.Sign(priv, raw), pub, v, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []any{c, approved} {
		if strings.Contains(fmt.Sprintf("%+v", value), c.ActorID) || strings.Contains(fmt.Sprintf("%+v", value), c.IntentSHA256) {
			t.Fatal("private approval diagnostic")
		}
	}
}
