package v1import

import (
	"crypto/ed25519"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestAcademyHistoryPreservationRequiresExplicitPolicies(t *testing.T) {
	a, _, pub, priv := archiveReviewFixture(t)
	a.Version = 2
	a.ContentPolicy = DeferredAcademyHistoryPolicy
	raw, _ := json.Marshal(a)
	if _, err := VerifyAcademyArchiveReview(raw, ed25519.Sign(priv, raw), pub, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*AcademyArchiveReview){
		func(a *AcademyArchiveReview) { a.ContentPolicy = "" },
		func(a *AcademyArchiveReview) { a.ContentPolicy = "discard_pending_history" },
		func(a *AcademyArchiveReview) { a.Version = 1 },
		func(a *AcademyArchiveReview) { a.BatchSize = 10 },
		func(a *AcademyArchiveReview) { a.RetentionDays = 181 },
	} {
		bad := a
		mutate(&bad)
		raw, _ := json.Marshal(bad)
		if _, err := VerifyAcademyArchiveReview(raw, ed25519.Sign(priv, raw), pub, time.Now()); err == nil {
			t.Fatal("unsafe or silently upgraded archive policy accepted")
		}
	}
	c := curriculumReviewConfig()
	c.Version = 5
	c.Archive = &AcademyArchiveProof{RunID: uuid.NewString(), SHA256: strings.Repeat("a", 64)}
	c.DeferredHistoryPolicy = DeferredAcademyHistoryPolicy
	if err := c.validate(time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, version := range []int{1, 2, 3, 4, 6} {
		bad := c
		bad.Version = version
		if bad.validate(time.Now()) == nil {
			t.Fatal("new policy accepted by older/unknown version")
		}
	}
	c.DeferredHistoryPolicy = ""
	if c.validate(time.Now()) == nil {
		t.Fatal("v5 accepted without explicit deferral policy")
	}
}

func TestAcademyWeekArchivePreservesRawValuesAndNulls(t *testing.T) {
	text := func(s string) *string { return &s }
	due := time.Date(2026, 12, 20, 16, 30, 0, 123456000, time.FixedZone("offset", 3600))
	w := legacyCurriculumWeek{ID: text("1"), CohortID: text("1"), Transcript: text(""), RecordingURL: text(" http://private.invalid/recording?token=restricted "), Instructions: text("Private — instructions\nline two\t"), DueAt: &due}
	old := academyWeekArchiveRecords(w, false)
	if len(old) != 1 || old[0].Field != "transcript" {
		t.Fatal("v1 allowlist expanded")
	}
	rows := academyWeekArchiveRecords(w, true)
	if len(rows) != 4 || rows[1].Value != *w.RecordingURL || rows[2].Value != *w.Instructions || rows[3].Value != "2026-12-20T15:30:00.123456Z" {
		t.Fatal("source values altered")
	}
	a, _, _, _ := archiveReviewFixture(t)
	a.Version = 2
	a.ContentPolicy = DeferredAcademyHistoryPolicy
	if err := validateAcademyArchiveRecords(a, rows); err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func([]archiveRecord) []archiveRecord{
		"duplicate":         func(r []archiveRecord) []archiveRecord { return append(r, r[0]) },
		"wrong parent":      func(r []archiveRecord) []archiveRecord { r[1].CohortID = "2"; return r },
		"wrong entity":      func(r []archiveRecord) []archiveRecord { r[1].Entity = "users"; return r },
		"unexpected field":  func(r []archiveRecord) []archiveRecord { r[1].Field = "password_hash"; return r },
		"noncanonical date": func(r []archiveRecord) []archiveRecord { r[3].Value = "2026-12-20T16:30:00.123456+01:00"; return r },
		"oversized":         func(r []archiveRecord) []archiveRecord { r[1].Value = strings.Repeat("x", 1048577); return r },
	} {
		t.Run(name, func(t *testing.T) {
			if validateAcademyArchiveRecords(a, mutate(append([]archiveRecord{}, rows...))) == nil {
				t.Fatal("invalid archive accepted")
			}
		})
	}
	a.Version = 1
	a.ContentPolicy = ""
	if validateAcademyArchiveRecords(a, rows) == nil {
		t.Fatal("new fields accepted in v1 archive")
	}
	w.Transcript = nil
	w.RecordingURL = nil
	w.Instructions = nil
	w.DueAt = nil
	if len(academyWeekArchiveRecords(w, true)) != 0 {
		t.Fatal("invented records for NULL fields")
	}
}

func TestAcademyDeferredHistoryProofAndRetention(t *testing.T) {
	a, key, pub, priv := archiveReviewFixture(t)
	c := curriculumReviewConfig()
	a.Config = c.Catalogue.Config
	a.RunID = uuid.NewString()
	a.Scope = AcademyArchiveScope
	a.Version = 2
	a.ContentPolicy = DeferredAcademyHistoryPolicy
	a.CurriculumRows = c.CurriculumRows
	a.CurriculumSHA256 = c.CurriculumSHA256
	c.Version = 5
	c.DeferredHistoryPolicy = DeferredAcademyHistoryPolicy
	due := c.Catalogue.CutoverAt.Add(-time.Hour)
	text := func(s string) *string { return &s }
	rows := []archiveRecord{{Entity: "cohorts", SourceID: "1", Field: "telegram_chat_id", Value: "private-routing"}}
	rows = append(rows, academyWeekArchiveRecords(legacyCurriculumWeek{ID: text("1"), CohortID: text("1"), Transcript: text("Private transcript"), RecordingURL: text(""), Instructions: text("Private — instructions\n"), DueAt: &due}, true)...)
	raw, _ := json.Marshal(a)
	payload := archivePayload{Review: raw, Signature: ed25519.Sign(priv, raw), Records: rows}
	plain, _ := json.Marshal(payload)
	dir := privateArchiveDir(t)
	_, digest, err := writeAcademyArchive(dir, a.RunID, key, plain)
	if err != nil {
		t.Fatal(err)
	}
	c.Archive = &AcademyArchiveProof{RunID: a.RunID, SHA256: digest}
	if err := verifyCatalogueArchive(c, dir, key, pub, rows, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"transcript", "recording_url", "assignment_instructions", "assignment_due_date"} {
		mismatch := append([]archiveRecord{}, rows...)
		for i := range mismatch {
			if mismatch[i].Field == field {
				mismatch[i].Value += "changed"
			}
		}
		if verifyCatalogueArchive(c, dir, key, pub, mismatch, time.Now()) == nil {
			t.Fatal("source field mismatch accepted", field)
		}
	}
	if verifyCatalogueArchive(c, dir, key, pub, rows[:len(rows)-1], time.Now()) == nil {
		t.Fatal("incomplete source coverage accepted")
	}
	old := c
	old.Version = 4
	old.DeferredHistoryPolicy = ""
	if verifyCatalogueArchive(old, dir, key, pub, rows, time.Now()) == nil {
		t.Fatal("archive v2 consumed by v4")
	}
	r, err := maintainAcademyArchive(dir, a.RunID, key, pub, false, time.Now())
	if err != nil || r.TranscriptRows != 1 || r.RecordingRows != 1 || r.AssignmentRows != 1 || r.DueDateRows != 1 || r.TargetWritten || r.FullMigrationComplete {
		t.Fatalf("archive verification: %+v %v", r, err)
	}
	if _, err := maintainAcademyArchive(dir, a.RunID, key, pub, true, a.deleteAt().Add(-time.Second)); err == nil {
		t.Fatal("premature purge accepted")
	}
	if verifyCatalogueArchive(c, dir, key, pub, rows, a.deleteAt()) == nil {
		t.Fatal("expired proof accepted")
	}
	if _, err := maintainAcademyArchive(dir, a.RunID, key, pub, true, a.deleteAt()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, a.RunID+".karchive")); !os.IsNotExist(err) {
		t.Fatal("expired archive remains")
	}
}
