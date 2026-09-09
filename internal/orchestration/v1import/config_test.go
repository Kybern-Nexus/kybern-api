package v1import

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func validConfig() Config {
	pinned := sourceManifest()
	return Config{Version: 1, Scope: Scope, RunID: uuid.NewString(), Namespace: uuid.NewString(), ActorID: uuid.NewString(),
		SourceCommit: pinned.Commit, MigrationTree: pinned.MigrationTree, SourceDatabase: "kybern_test_source", TargetDatabase: "kybern_test_target",
		CutoverAt: time.Now().UTC(), ExpiresAt: time.Now().Add(time.Hour).UTC(), SourceRows: 0, SourceSHA256: strings.Repeat("a", 64)}
}

func signConfig(t *testing.T, config Config) VerifiedConfig {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	verified, err := VerifyConfig(raw, ed25519.Sign(private, raw), public, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return verified
}

func TestConfigRejectsUntrustedAndUnexpectedInput(t *testing.T) {
	public, private, _ := ed25519.GenerateKey(rand.Reader)
	wrong, _, _ := ed25519.GenerateKey(rand.Reader)
	config := validConfig()
	raw, _ := json.Marshal(config)
	signature := ed25519.Sign(private, raw)
	if _, err := VerifyConfig(raw, signature, public, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name           string
		raw, signature []byte
		key            ed25519.PublicKey
	}{
		{"wrong key", raw, signature, wrong},
		{"no key", raw, signature, nil},
		{"tampered bytes", append(append([]byte{}, raw...), byte(' ')), signature, public},
		{"no signature", raw, nil, public},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := VerifyConfig(test.raw, test.signature, test.key, time.Now()); !errors.Is(err, ErrConfig) {
				t.Fatalf("error=%v", err)
			}
		})
	}
	for _, test := range []struct {
		name   string
		change func(*Config)
	}{
		{"production", func(c *Config) { c.TargetDatabase = "kybern_v2" }},
		{"unsupported scope", func(c *Config) { c.Scope = "all" }},
		{"expired", func(c *Config) { c.ExpiresAt = time.Now().Add(-time.Second) }},
		{"wrong source", func(c *Config) { c.SourceCommit = strings.Repeat("b", 40) }},
		{"same database", func(c *Config) { c.TargetDatabase = c.SourceDatabase }},
		{"nil actor", func(c *Config) { c.ActorID = uuid.Nil.String() }},
		{"negative count", func(c *Config) { c.SourceRows = -1 }},
		{"bad digest", func(c *Config) { c.SourceSHA256 = "abc" }},
		{"v1 batching not approved", func(c *Config) { c.BatchSize = 10 }},
		{"v2 requires batch size", func(c *Config) { c.Version = 2 }},
		{"oversized batch", func(c *Config) { c.Version = 2; c.BatchSize = 1001 }},
		{"unknown version", func(c *Config) { c.Version = 3; c.BatchSize = 10 }},
	} {
		t.Run(test.name, func(t *testing.T) {
			c := config
			test.change(&c)
			data, _ := json.Marshal(c)
			if _, err := VerifyConfig(data, ed25519.Sign(private, data), public, time.Now()); !errors.Is(err, ErrConfig) {
				t.Fatalf("error=%v", err)
			}
		})
	}
	for _, data := range [][]byte{append(append([]byte{}, raw...), []byte(` {}`)...), []byte(strings.Replace(string(raw), `"version":1`, `"version":1,"sql":"DROP TABLE contacts"`, 1))} {
		if _, err := VerifyConfig(data, ed25519.Sign(private, data), public, time.Now()); !errors.Is(err, ErrConfig) {
			t.Fatalf("invalid JSON contract accepted: %v", err)
		}
	}
	duplicate := []byte(strings.Replace(string(raw), `"version":1`, `"version":0,"version":1`, 1))
	if _, err := VerifyConfig(duplicate, ed25519.Sign(private, duplicate), public, time.Now()); !errors.Is(err, ErrConfig) {
		t.Fatal("duplicate signed configuration key accepted")
	}
	uppercase := []byte(strings.Replace(string(raw), `"version":1`, `"version":0,"VERSION":1`, 1))
	if _, err := VerifyConfig(uppercase, ed25519.Sign(private, uppercase), public, time.Now()); !errors.Is(err, ErrConfig) {
		t.Fatal("case-insensitive duplicate configuration key accepted")
	}
}

func TestReviewedBatchIntent(t *testing.T) {
	config := validConfig()
	config.Version, config.BatchSize = 2, 2
	_ = signConfig(t, config)
	digest := config.intentDigest()
	renewed := config
	renewed.ExpiresAt = renewed.ExpiresAt.Add(time.Hour)
	if renewed.intentDigest() != digest {
		t.Fatal("approval renewal changed intent")
	}
	for _, change := range []func(*Config){
		func(c *Config) { c.ActorID = uuid.NewString() },
		func(c *Config) { c.Namespace = uuid.NewString() },
		func(c *Config) { c.BatchSize++ },
		func(c *Config) { c.SourceRows++ },
		func(c *Config) { c.TargetDatabase += "_other" },
		func(c *Config) { c.CutoverAt = c.CutoverAt.Add(time.Second) },
	} {
		changed := config
		change(&changed)
		if changed.intentDigest() == digest {
			t.Fatal("changed intent retained digest")
		}
	}
}

func TestContactsTransformation(t *testing.T) {
	config := validConfig()
	created := config.CutoverAt.Add(-time.Hour)
	str := func(s string) *string { return &s }
	row := contact{ID: "42", FirstName: str(" Ada "), LastName: str(" Lovelace "), Email: str(" Ada@Example.com "), Message: str(" Please review our deployment infrastructure. "), CreatedAt: &created}
	lead, key, reason := transform(config, row)
	if reason != "" || lead.FirstName != "Ada" || lead.Email != "Ada@Example.com" || lead.NormalizedEmail != "ada@example.com" || lead.Company != "" || !lead.SubmittedAt.Equal(created) {
		t.Fatalf("transformation mismatch: reason=%s", reason)
	}
	if string(lead.ID) == row.ID || key.SourceID != row.ID {
		t.Fatal("source ID reused or lost")
	}
	again, _, _ := transform(config, row)
	if again.ID != lead.ID || again.Submission != lead.Submission {
		t.Fatal("unstable IDs or digest")
	}
	config.RunID = uuid.NewString()
	otherRun, _, _ := transform(config, row)
	if otherRun.ID != lead.ID {
		t.Fatal("run ID changed target identity")
	}
	config.Namespace = uuid.NewString()
	otherNamespace, _, _ := transform(config, row)
	if otherNamespace.ID == lead.ID {
		t.Fatal("namespace did not separate target identity")
	}
	row.FirstName = str(strings.Repeat("A", 101))
	if _, _, reason := transform(config, row); reason != "invalid_contact" {
		t.Fatal("oversized field was silently truncated")
	}
	row.CreatedAt = nil
	if _, _, reason := transform(config, row); reason != "invalid_timestamp" {
		t.Fatal("missing timestamp was fabricated")
	}
}
