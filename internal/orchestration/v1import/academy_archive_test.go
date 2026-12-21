package v1import

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func privateArchiveDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if e := os.Chmod(dir, 0700); e != nil {
		t.Fatal(e)
	}
	return dir
}

func archiveReviewFixture(t *testing.T) (AcademyArchiveReview, []byte, ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	key := make([]byte, 32)
	if _, e := rand.Read(key); e != nil {
		t.Fatal(e)
	}
	h := sha256.Sum256(key)
	c := AcademyArchiveReview{Config: validConfig(), CurriculumRows: 1, CurriculumSHA256: hex.EncodeToString(h[:]), CreatedAt: time.Now().UTC().Add(-time.Minute), RetentionDays: 180, Classification: "restricted_migration", AccessPolicy: "migration_administrators_only", KeySHA256: hex.EncodeToString(h[:])}
	c.Scope = AcademyArchiveScope
	c.SourceRows = 1
	c.CutoverAt = time.Now().UTC().Add(-time.Hour)
	c.ExpiresAt = time.Now().UTC().Add(time.Hour)
	pub, priv, e := ed25519.GenerateKey(rand.Reader)
	if e != nil {
		t.Fatal(e)
	}
	return c, key, pub, priv
}

func archivePlaintext(t *testing.T, c AcademyArchiveReview, priv ed25519.PrivateKey) []byte {
	t.Helper()
	raw, _ := json.Marshal(c)
	p := archivePayload{Review: raw, Signature: ed25519.Sign(priv, raw), Records: []archiveRecord{{Entity: "cohorts", SourceID: "1", Field: "telegram_chat_id", Value: "private-routing-value"}, {Entity: "cohort_weeks", SourceID: "1", CohortID: "1", Field: "transcript", Value: "private-transcript-value"}}}
	plain, e := json.Marshal(p)
	if e != nil {
		t.Fatal(e)
	}
	return plain
}

func TestAcademyArchiveSignatureAndPolicy(t *testing.T) {
	c, _, pub, priv := archiveReviewFixture(t)
	verify := func(c AcademyArchiveReview) error {
		raw, _ := json.Marshal(c)
		_, e := VerifyAcademyArchiveReview(raw, ed25519.Sign(priv, raw), pub, time.Now())
		return e
	}
	if e := verify(c); e != nil {
		t.Fatal(e)
	}
	for name, change := range map[string]func(*AcademyArchiveReview){
		"missing retention":    func(c *AcademyArchiveReview) { c.RetentionDays = 0 },
		"long retention":       func(c *AcademyArchiveReview) { c.RetentionDays = 181 },
		"short retention":      func(c *AcademyArchiveReview) { c.RetentionDays = 179 },
		"broad access":         func(c *AcademyArchiveReview) { c.AccessPolicy = "all_staff" },
		"wrong classification": func(c *AcademyArchiveReview) { c.Classification = "public" },
		"future creation":      func(c *AcademyArchiveReview) { c.CreatedAt = time.Now().Add(time.Minute) },
		"zero creation":        func(c *AcademyArchiveReview) { c.CreatedAt = time.Time{} },
		"bad key ID":           func(c *AcademyArchiveReview) { c.KeySHA256 = "bad" },
		"bad digest":           func(c *AcademyArchiveReview) { c.CurriculumSHA256 = "bad" },
		"v2 without policy":    func(c *AcademyArchiveReview) { c.Version = 2 },
		"wrong version":        func(c *AcademyArchiveReview) { c.Version = 3 },
	} {
		t.Run(name, func(t *testing.T) {
			copy := c
			change(&copy)
			if verify(copy) == nil {
				t.Fatal("unsafe policy accepted")
			}
		})
	}
	raw, _ := json.Marshal(c)
	sig := ed25519.Sign(priv, raw)
	if _, e := VerifyAcademyArchiveReview(append(raw, ' '), sig, pub, time.Now()); e == nil {
		t.Fatal("tampered signature accepted")
	}
	if _, e := ArchiveAcademy(t.Context(), VerifiedAcademyArchive{}, "", "", "", nil); e != ErrConfig {
		t.Fatal(e)
	}
}

func TestAcademyArchiveEncryptionReplayAndRetention(t *testing.T) {
	c, key, pub, priv := archiveReviewFixture(t)
	dir := privateArchiveDir(t)
	plain := archivePlaintext(t, c, priv)
	written, digest, e := writeAcademyArchive(dir, c.RunID, key, plain)
	if e != nil || !written {
		t.Fatalf("write %t %v", written, e)
	}
	path := filepath.Join(dir, c.RunID+".karchive")
	raw, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	if bytes.Contains(raw, []byte("private-transcript")) || bytes.Contains(raw, []byte("private-routing")) || bytes.Contains(raw, []byte(c.ActorID)) {
		t.Fatal("unencrypted content")
	}
	info, e := os.Stat(path)
	if e != nil || info.Mode().Perm() != 0600 {
		t.Fatal("unsafe file mode")
	}
	for i := 0; i < 2; i++ {
		w, h, e := writeAcademyArchive(dir, c.RunID, key, plain)
		if e != nil || w || h != digest {
			t.Fatal("replay changed ciphertext")
		}
	}
	r, e := maintainAcademyArchive(dir, c.RunID, key, pub, false, c.CreatedAt.Add(179*24*time.Hour))
	if e != nil || r.RoutingRows != 1 || r.TranscriptRows != 1 || !r.ArchiveMaterialized || r.RetentionDays != 180 || !r.DeleteAt.Equal(c.CreatedAt.Add(180*24*time.Hour)) {
		t.Fatalf("verify %+v %v", r, e)
	}
	if _, e = maintainAcademyArchive(dir, c.RunID, key, pub, true, c.deleteAt().Add(-time.Nanosecond)); e == nil {
		t.Fatal("premature purge")
	}
	if _, e = maintainAcademyArchive(dir, c.RunID, key, pub, false, c.deleteAt()); e == nil {
		t.Fatal("expired verification")
	}
	changed := c
	changed.ExpiresAt = changed.ExpiresAt.Add(time.Minute)
	if _, _, e = writeAcademyArchive(dir, c.RunID, key, archivePlaintext(t, changed, priv)); e == nil {
		t.Fatal("changed review overwrote archive")
	}
	r, e = maintainAcademyArchive(dir, c.RunID, key, pub, true, c.deleteAt())
	if e != nil || r.Status != "archive_purged" || r.ArchiveMaterialized {
		t.Fatalf("purge %+v %v", r, e)
	}
	if _, e = os.Stat(path); !os.IsNotExist(e) {
		t.Fatal("expired archive remains")
	}
}

func TestAcademyArchiveRejectsTamperKeysAndUnsafeFiles(t *testing.T) {
	c, key, pub, priv := archiveReviewFixture(t)
	dir := privateArchiveDir(t)
	plain := archivePlaintext(t, c, priv)
	if _, _, e := writeAcademyArchive(dir, c.RunID, key, plain); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, c.RunID+".karchive")
	wrong := bytes.Repeat([]byte{1}, 32)
	if _, e := MaintainAcademyArchive(dir, c.RunID, wrong, pub, false); e == nil {
		t.Fatal("wrong encryption key accepted")
	}
	wrongPub, _, _ := ed25519.GenerateKey(rand.Reader)
	if _, e := MaintainAcademyArchive(dir, c.RunID, key, wrongPub, false); e == nil {
		t.Fatal("wrong review key accepted")
	}
	if e := os.Chmod(path, 0644); e != nil {
		t.Fatal(e)
	}
	if _, e := MaintainAcademyArchive(dir, c.RunID, key, pub, false); e == nil {
		t.Fatal("public file accepted")
	}
	if e := os.Chmod(path, 0600); e != nil {
		t.Fatal(e)
	}
	raw, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	raw[len(raw)-1] ^= 1
	if e := os.WriteFile(path, raw, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := maintainAcademyArchive(dir, c.RunID, key, pub, true, c.deleteAt()); e == nil {
		t.Fatal("unauthenticated deletion")
	}
	if e := os.Remove(path); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink("missing", path); e != nil {
		t.Fatal(e)
	}
	if _, _, e := writeAcademyArchive(dir, c.RunID, key, plain); e == nil {
		t.Fatal("symlink followed")
	}
	if e := os.Chmod(dir, 0755); e != nil {
		t.Fatal(e)
	}
	if _, e := openArchiveDirectory(dir); !errors.Is(e, ErrArchive) {
		t.Fatal("unsafe directory accepted")
	}
}

func TestAcademyArchiveConcurrentNoReplace(t *testing.T) {
	c, key, _, priv := archiveReviewFixture(t)
	dir := privateArchiveDir(t)
	plain := archivePlaintext(t, c, priv)
	var wg sync.WaitGroup
	var mu sync.Mutex
	writes := 0
	hash := ""
	for range 6 {
		wg.Go(func() {
			w, h, e := writeAcademyArchive(dir, c.RunID, key, plain)
			mu.Lock()
			defer mu.Unlock()
			if e != nil {
				t.Error(e)
			}
			if w {
				writes++
			}
			if hash != "" && hash != h {
				t.Error("ciphertext drift")
			}
			hash = h
		})
	}
	wg.Wait()
	if writes != 1 {
		t.Fatalf("writes=%d", writes)
	}
	files, e := os.ReadDir(dir)
	if e != nil || len(files) != 1 {
		t.Fatal("temporary files remain")
	}
}

func TestAcademyArchiveCleanupOutlivesPinnedSourceRevision(t *testing.T) {
	c, key, pub, priv := archiveReviewFixture(t)
	c.SourceCommit = strings.Repeat("a", 40)
	raw, _ := json.Marshal(c)
	if _, e := VerifyAcademyArchiveReview(raw, ed25519.Sign(priv, raw), pub, time.Now()); e == nil {
		t.Fatal("export accepted an unpinned source")
	}
	dir := privateArchiveDir(t)
	if _, _, e := writeAcademyArchive(dir, c.RunID, key, archivePlaintext(t, c, priv)); e != nil {
		t.Fatal(e)
	}
	if _, e := maintainAcademyArchive(dir, c.RunID, key, pub, true, c.deleteAt()); e != nil {
		t.Fatal("historical signed archive could not be purged", e)
	}
}
