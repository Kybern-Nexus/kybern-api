package v1import

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestAcademyArchiveProofRequiresExplicitV4(t *testing.T) {
	c := curriculumReviewConfig()
	c.Version = 4
	if c.validate(time.Now()) == nil {
		t.Fatal("missing proof accepted")
	}
	c.Archive = &AcademyArchiveProof{RunID: uuid.NewString(), SHA256: strings.Repeat("a", 64)}
	if e := c.validate(time.Now()); e != nil {
		t.Fatal(e)
	}
	for _, version := range []int{1, 2, 3, 5} {
		c.Version = version
		if c.validate(time.Now()) == nil {
			t.Fatalf("proof accepted for v%d", version)
		}
	}
	c.Version = 4
	c.Archive.RunID = "../escape"
	if c.validate(time.Now()) == nil {
		t.Fatal("bad run accepted")
	}
}

func TestAcademyCatalogueArchiveProof(t *testing.T) {
	a, key, pub, priv := archiveReviewFixture(t)
	c := curriculumReviewConfig()
	a.Config = c.Catalogue.Config
	a.RunID = uuid.NewString()
	a.Scope, a.Version = AcademyArchiveScope, 1
	a.CurriculumRows, a.CurriculumSHA256 = c.CurriculumRows, c.CurriculumSHA256
	c.Version = 4
	dir := privateArchiveDir(t)
	var p archivePayload
	if e := json.Unmarshal(archivePlaintext(t, a, priv), &p); e != nil {
		t.Fatal(e)
	}
	expected := append([]archiveRecord(nil), p.Records...)
	// Preserve Unicode, newlines, and empty strings exactly, not trimmed.
	expected[0].Value = ""
	expected[1].Value = "Private — transcript\nline two"
	p.Records = append([]archiveRecord(nil), expected...)
	publish := func() {
		t.Helper()
		plain, _ := json.Marshal(p)
		_, digest, e := writeAcademyArchive(dir, a.RunID, key, plain)
		if e != nil {
			t.Fatal(e)
		}
		c.Archive = &AcademyArchiveProof{RunID: a.RunID, SHA256: digest}
	}
	publish()
	check := func(c AcademyCurriculumReview, k, trusted []byte, rows []archiveRecord, now time.Time) error {
		return verifyCatalogueArchive(c, dir, k, trusted, rows, now)
	}
	if e := check(c, key, pub, expected, time.Now()); e != nil {
		t.Fatal(e)
	}
	// Export review expiry does not discard a still-retained archive.
	if e := check(c, key, pub, expected, a.ExpiresAt.Add(time.Second)); e != nil {
		t.Fatal(e)
	}
	if e := check(c, key, pub, expected, a.deleteAt()); e == nil {
		t.Fatal("expired proof accepted")
	}
	if e := check(c, key, pub, expected, a.CreatedAt.Add(-time.Second)); e == nil {
		t.Fatal("future archive accepted")
	}
	wrong, _, _ := ed25519.GenerateKey(rand.Reader)
	if check(c, key, wrong, expected, time.Now()) == nil || check(c, make([]byte, 32), pub, expected, time.Now()) == nil {
		t.Fatal("wrong key accepted")
	}
	for name, change := range map[string]func(*AcademyCurriculumReview){
		"actor":             func(c *AcademyCurriculumReview) { c.Catalogue.ActorID = uuid.NewString() },
		"namespace":         func(c *AcademyCurriculumReview) { c.Catalogue.Namespace = uuid.NewString() },
		"target":            func(c *AcademyCurriculumReview) { c.Catalogue.TargetDatabase = "kybern_test_other" },
		"source":            func(c *AcademyCurriculumReview) { c.Catalogue.SourceDatabase = "other" },
		"cutover":           func(c *AcademyCurriculumReview) { c.Catalogue.CutoverAt = c.Catalogue.CutoverAt.Add(time.Second) },
		"cohort digest":     func(c *AcademyCurriculumReview) { c.Catalogue.SourceSHA256 = strings.Repeat("0", 64) },
		"curriculum digest": func(c *AcademyCurriculumReview) { c.CurriculumSHA256 = strings.Repeat("0", 64) },
		"cohort count":      func(c *AcademyCurriculumReview) { c.Catalogue.SourceRows++ },
		"curriculum count":  func(c *AcademyCurriculumReview) { c.CurriculumRows++ },
		"source pin":        func(c *AcademyCurriculumReview) { c.Catalogue.SourceCommit = strings.Repeat("0", 40) },
	} {
		t.Run(name, func(t *testing.T) {
			copy := c
			change(&copy)
			if check(copy, key, pub, expected, time.Now()) == nil {
				t.Fatal("mismatched binding accepted")
			}
		})
	}
	// Correctly encrypted, checksum-rebound files are still insufficient if
	// their records differ from the reviewed source. Signatures alone bind
	// snapshots, so this tests beyond AEAD tamper protection.
	for _, kind := range []string{"omitted", "extra", "value", "parent", "field", "duplicate"} {
		t.Run(kind, func(t *testing.T) {
			if e := os.Remove(filepath.Join(dir, a.RunID+".karchive")); e != nil {
				t.Fatal(e)
			}
			p.Records = append([]archiveRecord(nil), expected...)
			switch kind {
			case "omitted":
				p.Records = p.Records[:1]
			case "extra":
				p.Records = append(p.Records, archiveRecord{Entity: "cohort_weeks", SourceID: "2", CohortID: "1", Field: "transcript", Value: "extra"})
			case "value":
				p.Records[1].Value = "replacement"
			case "parent":
				p.Records[1].CohortID = "2"
			case "field":
				p.Records[1].Field = "password"
			case "duplicate":
				p.Records = append(p.Records, p.Records[0])
			}
			publish()
			if check(c, key, pub, expected, time.Now()) == nil {
				t.Fatal("forged archive accepted")
			}
		})
	}
}
