package v1import

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
)

func assignmentMediaFixture() AssignmentMediaManifest {
	c := AssignmentMediaManifest{Config: validConfig(), TargetSchemaVersion: AcademyApplyTargetVersion, ParentRunID: uuid.NewString(), ReviewedAt: time.Now().UTC().Add(-time.Minute), SourceBucket: "legacy-source", SourcePrefix: "legacy/", TargetBucket: "legacy-target", TargetPrefix: "legacy-imports/"}
	c.Scope = AssignmentMediaScope
	c.CutoverAt = time.Now().UTC().Add(-time.Hour)
	c.SourceRows = 1
	c.ResultSourceIDs = []string{uuid.NewString()}
	c.Files = []AssignmentMediaDecision{{ResultSourceID: c.ResultSourceIDs[0], Position: 1, SourceKey: "legacy/document.pdf", Disposition: "copy", EvidenceRef: "media/document-1", SourceETag: `"source-etag"`, SourceVersionID: "version-1", SourceContentType: "application/octet-stream", Filename: "evidence.pdf", ContentType: "application/pdf", SizeBytes: 20, SHA256: c.SourceSHA256}}
	return c
}
func TestAssignmentMediaManifestFailsClosed(t *testing.T) {
	pub, key, _ := ed25519.GenerateKey(rand.Reader)
	verify := func(c AssignmentMediaManifest) (VerifiedAssignmentMedia, error) {
		raw, _ := json.Marshal(c)
		return VerifyAssignmentMedia(raw, ed25519.Sign(key, raw), pub, time.Now())
	}
	if _, err := verify(assignmentMediaFixture()); err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*AssignmentMediaManifest){
		"production DB":       func(c *AssignmentMediaManifest) { c.TargetDatabase = "kybern_v2" },
		"same bucket":         func(c *AssignmentMediaManifest) { c.TargetBucket = c.SourceBucket },
		"live prefix":         func(c *AssignmentMediaManifest) { c.TargetPrefix = "assignments/" },
		"wrong source prefix": func(c *AssignmentMediaManifest) { c.Files[0].SourceKey = "other/document.pdf" },
		"URL source":          func(c *AssignmentMediaManifest) { c.Files[0].SourceKey = "https://external.test/private" },
		"traversal":           func(c *AssignmentMediaManifest) { c.Files[0].SourceKey = "legacy/../private" },
		"unmapped result":     func(c *AssignmentMediaManifest) { c.Files[0].ResultSourceID = uuid.NewString() },
		"uncovered file":      func(c *AssignmentMediaManifest) { c.SourceRows++ },
		"unknown schema":      func(c *AssignmentMediaManifest) { c.TargetSchemaVersion-- },
		"missing ETag":        func(c *AssignmentMediaManifest) { c.Files[0].SourceETag = "" },
		"invalid checksum":    func(c *AssignmentMediaManifest) { c.Files[0].SHA256 = "not-a-checksum" },
		"large file":          func(c *AssignmentMediaManifest) { c.Files[0].SizeBytes = 51 << 20 },
		"active content":      func(c *AssignmentMediaManifest) { c.Files[0].ContentType = "text/html" },
		"unsafe filename":     func(c *AssignmentMediaManifest) { c.Files[0].Filename = "../unsafe.pdf" },
		"hold with copy fields": func(c *AssignmentMediaManifest) {
			c.Files[0].Disposition = "hold"
			c.Files[0].HoldReason = "missing_evidence"
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := assignmentMediaFixture()
			mutate(&c)
			if _, err := verify(c); err == nil {
				t.Fatal("untrusted media manifest accepted")
			}
		})
	}
	c := assignmentMediaFixture()
	v, err := verify(c)
	if err != nil {
		t.Fatal(err)
	}
	c.ExpiresAt = c.ExpiresAt.Add(time.Hour)
	renewal, err := verify(c)
	if err != nil || renewal.digest != v.digest {
		t.Fatal("expiry renewal changed immutable intent", err)
	}
	c.Files[0].EvidenceRef = "media/other-review"
	changed, err := verify(c)
	if err != nil || changed.digest == v.digest {
		t.Fatal("changed source decision not bound to object provenance", err)
	}
	if _, err := RunAssignmentMediaCopy(t.Context(), v, "", "copy", c.boundary(), nil, nil); err != ErrConfig {
		t.Fatal("validation-only manifest reached dependencies", err)
	}
}
