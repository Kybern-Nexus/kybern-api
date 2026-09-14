package v1import

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"testing"
	"time"
)

func signRoster(t *testing.T, c WorkforceRosterReview) VerifiedWorkforceRoster {
	t.Helper()
	key, secret, _ := ed25519.GenerateKey(rand.Reader)
	raw, _ := json.Marshal(c)
	v, err := VerifyWorkforceRoster(raw, ed25519.Sign(secret, raw), key, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestWorkforceApplyRequiresSeparateApproval(t *testing.T) {
	c := rosterConfig()
	if _, err := ApplyWorkforceRoster(t.Context(), signRoster(t, c), ""); err != ErrConfig {
		t.Fatalf("v1 write: %v", err)
	}
	c.Version = 2
	if _, err := ApplyWorkforceRoster(t.Context(), signRoster(t, c), ""); err != ErrTarget {
		t.Fatal(err)
	}
	digest := c.intentDigest()
	c.ExpiresAt = c.ExpiresAt.Add(time.Hour)
	if c.intentDigest() != digest {
		t.Fatal("expiry renewal changed intent")
	}
	c.Members[0].EvidenceRef = "different-evidence"
	if c.intentDigest() == digest {
		t.Fatal("evidence not bound to run intent")
	}
}
