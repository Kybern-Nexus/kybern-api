package v1import

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/media"
	"github.com/jackc/pgx/v5/pgtype"
)

const AssignmentMediaScope = "academy_assignment_media_copy"

type MediaCopyBoundary struct{ SourceBucket, SourcePrefix, TargetBucket, TargetPrefix string }
type AssignmentMediaManifest struct {
	Config
	TargetSchemaVersion int                       `json:"target_schema_version"`
	ReviewedAt          time.Time                 `json:"reviewed_at"`
	ParentRunID         string                    `json:"parent_run_id"`
	ResultSourceIDs     []string                  `json:"result_source_ids"`
	SourceBucket        string                    `json:"source_bucket"`
	SourcePrefix        string                    `json:"source_prefix"`
	TargetBucket        string                    `json:"target_bucket"`
	TargetPrefix        string                    `json:"target_prefix"`
	Files               []AssignmentMediaDecision `json:"files"`
}
type AssignmentMediaDecision struct {
	ResultSourceID    string `json:"result_source_id"`
	Position          int    `json:"position"`
	SourceKey         string `json:"source_key"`
	Disposition       string `json:"disposition"`
	HoldReason        string `json:"hold_reason,omitempty"`
	EvidenceRef       string `json:"evidence_ref"`
	SourceETag        string `json:"source_etag,omitempty"`
	SourceVersionID   string `json:"source_version_id,omitempty"`
	SourceContentType string `json:"source_content_type,omitempty"`
	Filename          string `json:"filename,omitempty"`
	ContentType       string `json:"content_type,omitempty"`
	SizeBytes         int64  `json:"size_bytes,omitempty"`
	SHA256            string `json:"sha256,omitempty"`
}
type VerifiedAssignmentMedia struct {
	config    AssignmentMediaManifest
	digest    [32]byte
	verified  bool
	proofOnly bool
}

func (AssignmentMediaManifest) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED ASSIGNMENT MEDIA MANIFEST]")
}
func (AssignmentMediaDecision) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED ASSIGNMENT MEDIA DECISION]")
}
func (VerifiedAssignmentMedia) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED VERIFIED ASSIGNMENT MEDIA]")
}
func VerifyAssignmentMedia(raw, sig []byte, key ed25519.PublicKey, now time.Time) (VerifiedAssignmentMedia, error) {
	return verifyAssignmentMedia(raw, sig, key, now, false)
}
func verifyAssignmentMedia(raw, sig []byte, key ed25519.PublicKey, now time.Time, proofOnly bool) (VerifiedAssignmentMedia, error) {
	if len(raw) == 0 || len(raw) > MaxIdentityReviewBytes || len(key) != ed25519.PublicKeySize || len(sig) != ed25519.SignatureSize || !ed25519.Verify(key, raw, sig) || !uniqueFields(raw) {
		return VerifiedAssignmentMedia{}, ErrConfig
	}
	v := VerifiedAssignmentMedia{verified: true, proofOnly: proofOnly}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&v.config) != nil || d.Decode(new(any)) != io.EOF || v.validate(now) != nil {
		return VerifiedAssignmentMedia{}, ErrConfig
	}
	intent := v.config
	intent.ExpiresAt = time.Time{}
	canonical, _ := json.Marshal(intent)
	v.digest = sha256.Sum256(append([]byte("kybern-v1/assignment-media-intent/v1\x00"), canonical...))
	return v, nil
}
func mediaKey(s string) bool {
	if len(s) < 1 || len(s) > 512 || strings.HasPrefix(s, "/") || strings.ContainsAny(s, "\\:") || path.Clean(s) != s {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}
func mediaPrefix(s string) bool {
	return strings.HasSuffix(s, "/") && mediaKey(strings.TrimSuffix(s, "/"))
}
func mediaBucket(s string) bool {
	if len(s) < 3 || len(s) > 63 || strings.HasPrefix(s, ".") || strings.HasSuffix(s, ".") || strings.Contains(s, "..") {
		return false
	}
	for _, r := range s {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '.') {
			return false
		}
	}
	return true
}
func mediaSafeText(s string) bool {
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}
func (v VerifiedAssignmentMedia) validate(now time.Time) error {
	c := v.config
	validSchema := c.TargetSchemaVersion == AcademyApplyTargetVersion
	if v.proofOnly {
		if c.ReviewedAt.After(now) {
			return ErrConfig
		}
		now = c.ReviewedAt // A historical signed proof is not current write authority.
		validSchema = validSchema || c.TargetSchemaVersion == 57
	}
	b := c.Config
	b.Scope = Scope
	b.Version = 1
	if !v.verified || b.validate(now) != nil || c.Scope != AssignmentMediaScope || (c.Version != 1 && c.Version != 2) || c.BatchSize != 0 || !validSchema || !canonicalUUID(c.ParentRunID) || c.RunID == c.ParentRunID || !c.ReviewedAt.After(c.CutoverAt) || c.ReviewedAt.After(now) || !c.ReviewedAt.Before(c.ExpiresAt) || len(c.ResultSourceIDs) < 1 || len(c.ResultSourceIDs) > 1000 || len(c.Files) > 1000 || int64(len(c.Files)) != c.SourceRows || !mediaBucket(c.SourceBucket) || !mediaBucket(c.TargetBucket) || c.SourceBucket == c.TargetBucket || !mediaPrefix(c.SourcePrefix) || !mediaPrefix(c.TargetPrefix) || !strings.HasPrefix(c.TargetPrefix, "legacy-imports/") {
		return ErrConfig
	}
	results := map[string]bool{}
	for _, id := range c.ResultSourceIDs {
		if !canonicalUUID(id) || results[id] {
			return ErrConfig
		}
		results[id] = true
	}
	seen := map[string]bool{}
	var size int64
	for _, f := range c.Files {
		ref := f.reference()
		if !results[f.ResultSourceID] || f.Position < 1 || f.Position > 100 || seen[ref] || len(f.SourceKey) > 4096 || !validRosterEvidence(f.EvidenceRef) {
			return ErrConfig
		}
		seen[ref] = true
		if f.Disposition == "hold" {
			if !learningHold(f.HoldReason) || f.SourceETag != "" || f.SourceVersionID != "" || f.SourceContentType != "" || f.Filename != "" || f.ContentType != "" || f.SizeBytes != 0 || f.SHA256 != "" {
				return ErrConfig
			}
			continue
		}
		if len(c.targetKey(f)) > 512 {
			return ErrConfig
		}
		if f.Disposition != "copy" || f.HoldReason != "" || !mediaKey(f.SourceKey) || !strings.HasPrefix(f.SourceKey, c.SourcePrefix) || len(f.SourceETag) < 2 || len(f.SourceETag) > 256 || !strings.HasPrefix(f.SourceETag, `"`) || !strings.HasSuffix(f.SourceETag, `"`) || !mediaSafeText(f.SourceETag) || len(f.SourceVersionID) > 1024 || !mediaSafeText(f.SourceVersionID) || len(f.SourceContentType) > 100 || !mediaSafeText(f.SourceContentType) || len(f.Filename) < 1 || len(f.Filename) > 255 || path.Base(f.Filename) != f.Filename || strings.Contains(f.Filename, "\\") || !mediaSafeText(f.Filename) || strings.TrimSpace(f.Filename) != f.Filename || f.SizeBytes < 1 || f.SizeBytes > academy.MaximumAssignmentFileBytes || !digestString(f.SHA256) {
			return ErrConfig
		}
		switch f.ContentType {
		case "application/pdf", "image/png", "image/jpeg", "image/webp", "text/plain", "application/zip", "application/vnd.openxmlformats-officedocument.wordprocessingml.document":
		default:
			return ErrConfig
		}
		size += f.SizeBytes
		if size > 1<<30 {
			return ErrConfig
		}
	}
	return nil
}
func digestString(s string) bool {
	b, e := hex.DecodeString(s)
	return e == nil && len(b) == 32 && hex.EncodeToString(b) == s
}
func (f AssignmentMediaDecision) reference() string {
	return f.ResultSourceID + "/" + strconv.Itoa(f.Position)
}
func (c AssignmentMediaManifest) boundary() MediaCopyBoundary {
	return MediaCopyBoundary{c.SourceBucket, c.SourcePrefix, c.TargetBucket, c.TargetPrefix}
}
func (c AssignmentMediaManifest) targetKey(f AssignmentMediaDecision) string {
	return c.TargetPrefix + c.RunID + "/" + f.reference()
}
func (v VerifiedAssignmentMedia) metadata(f AssignmentMediaDecision) media.Metadata {
	return media.Metadata{Filename: f.Filename, ContentType: f.ContentType, SizeBytes: f.SizeBytes, SHA256: f.SHA256, MigrationRunID: v.config.RunID, MigrationIntentSHA256: hex.EncodeToString(v.digest[:])}
}

// The referenced keys come from immutable imported submission evidence, not
// caller-chosen URLs. Each selected parent result has complete position coverage.
func withAssignmentMediaRead(ctx context.Context, v VerifiedAssignmentMedia, db *database.Pool, inspect func(database.Transaction) error) error {
	c := v.config
	if v.validate(time.Now()) != nil {
		return ErrConfig
	}
	return db.WithinTransaction(ctx, func(tx database.Transaction) error {
		if _, err := tx.Exec(ctx, `SET TRANSACTION ISOLATION LEVEL REPEATABLE READ READ ONLY; SET LOCAL statement_timeout='10s'`); err != nil {
			return ErrUnavailable
		}
		for _, p := range []string{identity.PermissionImportLegacyPrincipals, PermissionApplyLearningHistory, academy.PermissionAssignmentManage} {
			if err := checkTargetPermission(ctx, tx, c.Config, p); err != nil {
				return err
			}
		}
		if inspect != nil {
			return inspect(tx)
		}
		return nil
	})
}
func checkAssignmentMediaReferences(ctx context.Context, v VerifiedAssignmentMedia, db *database.Pool) error {
	return withAssignmentMediaRead(ctx, v, db, func(tx database.Transaction) error {
		return inspectAssignmentMediaReferences(ctx, tx, v.config)
	})
}
func inspectAssignmentMediaReferences(ctx context.Context, tx database.Transaction, c AssignmentMediaManifest) error {
	digest, _ := hex.DecodeString(c.SourceSHA256)
	rows, err := tx.Query(ctx, `SELECT a.source_id::text,a.source_record->>'submission_file_keys' FROM academy.legacy_assignment_results a JOIN shared.import_runs r ON r.id=a.import_run_id AND r.scope=$4 JOIN shared.import_completions z ON z.run_id=r.id WHERE a.import_run_id=$1::uuid AND a.source_digest=$2 AND a.cutover_at=$3 AND a.source_id=ANY($5::uuid[]) ORDER BY a.source_id`, c.ParentRunID, digest, c.CutoverAt, AssignmentHistoryImportScope, c.ResultSourceIDs)
	if err != nil {
		return ErrUnavailable
	}
	defer rows.Close()
	refs := map[string]string{}
	count := 0
	for rows.Next() {
		var id string
		var raw *string
		if rows.Scan(&id, &raw) != nil {
			return ErrUnavailable
		}
		count++
		if raw == nil || strings.TrimSpace(*raw) == "" {
			continue
		}
		var keys []string
		if pgtype.NewMap().Scan(pgtype.TextArrayOID, pgtype.TextFormatCode, []byte(*raw), &keys) != nil || len(keys) > 100 {
			return ErrSource
		}
		for i, key := range keys {
			refs[id+"/"+strconv.Itoa(i+1)] = key
		}
	}
	if rows.Err() != nil {
		return ErrUnavailable
	}
	if count != len(c.ResultSourceIDs) || len(refs) != len(c.Files) {
		return ErrSource
	}
	for _, f := range c.Files {
		key, ok := refs[f.reference()]
		if !ok || key != f.SourceKey {
			return ErrSource
		}
	}
	return nil
}
