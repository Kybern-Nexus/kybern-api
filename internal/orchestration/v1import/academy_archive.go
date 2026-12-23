package v1import

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
)

const AcademyArchiveScope = "academy_restricted_archive"
const AcademyArchiveRetentionDays = 180

var ErrArchive = errors.New("archive unavailable, untrusted, expired or outside retention policy")

// AcademyArchiveReview authorizes ONLY encrypted local archival. It is not a
// catalogue approval, import receipt, permission grant or production cutover.
type AcademyArchiveReview struct {
	Config
	CurriculumRows   int64     `json:"curriculum_rows"`
	CurriculumSHA256 string    `json:"curriculum_sha256"`
	CreatedAt        time.Time `json:"created_at"`
	RetentionDays    int       `json:"retention_days"`
	Classification   string    `json:"classification"`
	AccessPolicy     string    `json:"access_policy"`
	KeySHA256        string    `json:"key_sha256"`
	ContentPolicy    string    `json:"content_policy,omitempty"`
}

type VerifiedAcademyArchive struct {
	config              AcademyArchiveReview
	raw, signature, key []byte
	verified            bool
}

func VerifyAcademyArchiveReview(raw, signature []byte, key ed25519.PublicKey, now time.Time) (VerifiedAcademyArchive, error) {
	return verifyAcademyArchiveReview(raw, signature, key, now, true)
}

func verifyAcademyArchiveReview(raw, signature []byte, key ed25519.PublicKey, now time.Time, requireCurrentSource bool) (VerifiedAcademyArchive, error) {
	if len(raw) == 0 || len(raw) > MaxConfigBytes || len(signature) != ed25519.SignatureSize || len(key) != ed25519.PublicKeySize || !ed25519.Verify(key, raw, signature) || !uniqueFields(raw) {
		return VerifiedAcademyArchive{}, ErrConfig
	}
	var c AcademyArchiveReview
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&c) != nil || d.Decode(new(any)) != io.EOF || c.validatePolicy(now, requireCurrentSource) != nil {
		return VerifiedAcademyArchive{}, ErrConfig
	}
	return VerifiedAcademyArchive{config: c, raw: bytes.Clone(raw), signature: bytes.Clone(signature), key: bytes.Clone(key), verified: true}, nil
}

func (c AcademyArchiveReview) validate(now time.Time) error {
	return c.validatePolicy(now, true)
}

func (c AcademyArchiveReview) validatePolicy(now time.Time, requireCurrentSource bool) error {
	b := c.Config
	b.Scope = Scope
	// Archive v2 is a separately signed preservation policy, not Config's
	// batched write mode. It retains the same atomic archive envelope.
	if c.Version == 2 {
		b.Version = 1
	}
	if !requireCurrentSource {
		// An authenticated old archive must remain disposable after the ETL's
		// currently pinned source revision changes. Never relax this for export.
		for _, s := range []string{b.SourceCommit, b.MigrationTree} {
			h, e := hex.DecodeString(s)
			if e != nil || len(h) != 20 || hex.EncodeToString(h) != s {
				return ErrConfig
			}
		}
		pin := sourceManifest()
		b.SourceCommit = pin.Commit
		b.MigrationTree = pin.MigrationTree
	}
	if b.validate(now) != nil || c.Scope != AcademyArchiveScope || (c.Version != 1 && c.Version != 2) || c.BatchSize != 0 || c.SourceRows < 1 || c.SourceRows > 10000 || c.CurriculumRows < 0 || c.CurriculumRows > 10000 || c.CutoverAt.After(now) || c.CreatedAt.Before(c.CutoverAt) || c.CreatedAt.After(now) || !c.CreatedAt.Before(c.ExpiresAt) || !now.Before(c.deleteAt()) || c.RetentionDays != AcademyArchiveRetentionDays || c.Classification != "restricted_migration" || c.AccessPolicy != "migration_administrators_only" {
		return ErrConfig
	}
	if c.Version == 1 && c.ContentPolicy != "" || c.Version == 2 && c.ContentPolicy != DeferredAcademyHistoryPolicy {
		return ErrConfig
	}
	for _, s := range []string{c.CurriculumSHA256, c.KeySHA256} {
		h, e := hex.DecodeString(s)
		if e != nil || len(h) != 32 || hex.EncodeToString(h) != s {
			return ErrConfig
		}
	}
	return nil
}

func (c AcademyArchiveReview) deleteAt() time.Time { return c.CreatedAt.Add(180 * 24 * time.Hour) }

type archiveRecord struct {
	Entity   string `json:"entity"`
	SourceID string `json:"source_id"`
	CohortID string `json:"cohort_id,omitempty"`
	Field    string `json:"field"`
	Value    string `json:"value"`
}

type archivePayload struct {
	Review    []byte          `json:"review"`
	Signature []byte          `json:"signature"`
	Records   []archiveRecord `json:"records"`
}

type AcademyArchiveReport struct {
	RunID                 string    `json:"run_id"`
	Status                string    `json:"status"`
	RoutingRows           int64     `json:"routing_rows"`
	TranscriptRows        int64     `json:"transcript_rows"`
	RecordingRows         int64     `json:"recording_rows"`
	AssignmentRows        int64     `json:"assignment_rows"`
	DueDateRows           int64     `json:"due_date_rows"`
	SHA256                string    `json:"sha256,omitempty"` // Ciphertext checksum, never a low-entropy field digest.
	Classification        string    `json:"classification"`
	AccessPolicy          string    `json:"access_policy"`
	RetentionDays         int       `json:"retention_days"`
	DeleteAt              time.Time `json:"delete_at"`
	ArchiveMaterialized   bool      `json:"archive_materialized"`
	ArchiveWritten        bool      `json:"archive_written"`
	TargetWritten         bool      `json:"target_written"`
	FullMigrationComplete bool      `json:"full_migration_complete"`
}

func archiveReport(c AcademyArchiveReview, records []archiveRecord) AcademyArchiveReport {
	r := AcademyArchiveReport{RunID: c.RunID, Status: "blocked", Classification: c.Classification, AccessPolicy: c.AccessPolicy, RetentionDays: c.RetentionDays, DeleteAt: c.deleteAt()}
	for _, v := range records {
		switch v.Field {
		case "telegram_chat_id":
			r.RoutingRows++
		case "transcript":
			r.TranscriptRows++
		case "recording_url":
			r.RecordingRows++
		case "assignment_instructions":
			r.AssignmentRows++
		case "assignment_due_date":
			r.DueDateRows++
		}
	}
	return r
}

// ArchiveAcademy writes only the allow-listed values. Both snapshots must match
// the signed review. Invalid curriculum content may be archived for preservation
// but is never promoted to valid operational data by this command.
func ArchiveAcademy(ctx context.Context, v VerifiedAcademyArchive, sourceURL, targetURL, directory string, encryptionKey []byte) (AcademyArchiveReport, error) {
	r := AcademyArchiveReport{Status: "blocked"}
	c := v.config
	if !v.verified || c.validate(time.Now()) != nil {
		return r, ErrConfig
	}
	if !archiveKeyMatches(c, encryptionKey) {
		return r, ErrArchive
	}
	var records []archiveRecord
	seen := map[string]bool{}
	s, e := inspectAcademyCohortRows(ctx, sourceURL, c.CutoverAt, func(co legacyCohort) error {
		if !canonicalLegacyInteger(co.ID) || seen[*co.ID] {
			return ErrSource
		}
		seen[*co.ID] = true
		if co.TelegramChatID != nil {
			records = append(records, archiveRecord{Entity: "cohorts", SourceID: *co.ID, Field: "telegram_chat_id", Value: *co.TelegramChatID})
		}
		return nil
	})
	if e != nil {
		return r, e
	}
	if !s.Snapshot.matchesPin(c) || s.Snapshot.Database != c.SourceDatabase || s.Snapshot.Rows != c.SourceRows || s.Snapshot.SHA256 != c.SourceSHA256 {
		return r, ErrSource
	}
	seenWeeks := map[string]bool{}
	w, e := inspectAcademyCurriculumRows(ctx, sourceURL, c.CutoverAt, func(w legacyCurriculumWeek) error {
		if !canonicalLegacyInteger(w.ID) || !canonicalLegacyInteger(w.CohortID) || !seen[*w.CohortID] || seenWeeks[*w.ID] {
			return ErrSource
		}
		seenWeeks[*w.ID] = true
		records = append(records, academyWeekArchiveRecords(w, c.Version == 2)...)
		return nil
	})
	if e != nil {
		return r, e
	}
	if !w.Snapshot.matchesPin(c) || w.Snapshot.Database != c.SourceDatabase || w.Snapshot.Rows != c.CurriculumRows || w.Snapshot.SHA256 != c.CurriculumSHA256 || w.Cohorts != int(c.SourceRows) {
		return r, ErrSource
	}
	r = archiveReport(c, records)
	if r.RoutingRows != s.RoutingArchiveRows || r.TranscriptRows != w.TranscriptArchiveRows {
		return r, ErrSource
	}
	if validateAcademyArchiveRecords(c, records) != nil {
		return r, ErrArchive
	}
	plain, e := json.Marshal(archivePayload{Review: v.raw, Signature: v.signature, Records: records})
	if e != nil || len(plain) > maxArchivePlaintext {
		return r, ErrArchive
	}
	defer clear(plain)
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	db, e := database.Open(ctx, targetURL)
	if e != nil {
		return r, ErrUnavailable
	}
	defer db.Close()
	var written bool
	var digest string
	e = db.WithinTransaction(ctx, func(tx database.Transaction) error {
		if _, e := tx.Exec(ctx, `SET LOCAL lock_timeout='3s'; SET LOCAL statement_timeout='10s'`); e != nil {
			return ErrUnavailable
		}
		if e := identity.LockMigrationAuthorization(ctx, tx); e != nil {
			return ErrUnavailable
		}
		for _, p := range []string{identity.PermissionImportLegacyPrincipals, academy.PermissionCohortAdminister, academy.PermissionCourseAdminister, academy.PermissionCurriculumReview, academy.PermissionRecordMigrationApproval} {
			if e := checkTargetPermission(ctx, tx, c.Config, p); e != nil {
				return e
			}
		}
		if c.validate(time.Now()) != nil {
			return ErrConfig
		}
		var e error
		written, digest, e = writeAcademyArchive(directory, c.RunID, encryptionKey, plain)
		return e
	})
	if e != nil {
		if errors.Is(e, ErrArchive) {
			return r, ErrArchive
		}
		return r, safeError(ctx, e)
	}
	r.Status = "archive_written"
	if !written {
		r.Status = "archive_replayed"
	}
	r.SHA256 = digest
	r.ArchiveMaterialized = true
	r.ArchiveWritten = written
	return r, nil
}

func archiveKeyMatches(c AcademyArchiveReview, key []byte) bool {
	if len(key) != 32 || bytes.Equal(key, make([]byte, 32)) {
		return false
	}
	h := sha256.Sum256(key)
	return hex.EncodeToString(h[:]) == c.KeySHA256
}
