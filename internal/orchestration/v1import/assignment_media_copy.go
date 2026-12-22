package v1import

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/media"
)

type AssignmentMediaCopyReport struct {
	Status                       string `json:"status"`
	References                   int    `json:"references"`
	Held                         int    `json:"held"`
	SourceVerified               int    `json:"source_verified"`
	TargetVerified               int    `json:"target_verified"`
	Copied                       int    `json:"copied"`
	Reused                       int    `json:"reused"`
	CopiedBytes                  int64  `json:"copied_bytes"`
	SubmissionReferencesVerified bool   `json:"submission_references_verified"`
	SelectedObjectsVerified      bool   `json:"selected_objects_verified"`
	LearnerDeliveryEnabled       bool   `json:"learner_delivery_enabled"`
	FullMigrationComplete        bool   `json:"full_migration_complete"`
	PartialStagingPossible       bool   `json:"partial_staging_possible"`
}

// Object storage and PostgreSQL are not one transaction. No DB transaction is
// held across network I/O. Private, provenance-marked objects may survive a
// failed run; matching retries verify actual bytes instead of overwriting them.
func RunAssignmentMediaCopy(ctx context.Context, v VerifiedAssignmentMedia, targetURL, mode string, boundary MediaCopyBoundary, source media.Source, target media.Storage) (AssignmentMediaCopyReport, error) {
	blocked := AssignmentMediaCopyReport{Status: "blocked"}
	if v.proofOnly || v.validate(time.Now()) != nil || boundary != v.config.boundary() || (mode != "validate" && mode != "copy" && mode != "verify") || mode != "validate" && v.config.Version != 2 || source == nil || target == nil {
		return blocked, ErrConfig
	}
	if mode == "copy" {
		copies := 0
		for _, f := range v.config.Files {
			if f.Disposition == "copy" {
				copies++
			}
		}
		if copies == 0 {
			return blocked, ErrConfig
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	blocked.PartialStagingPossible = mode == "copy"
	db, err := database.Open(ctx, targetURL)
	if err != nil {
		return blocked, ErrUnavailable
	}
	defer db.Close()
	check := func() error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return withAssignmentMediaRead(ctx, v, db, nil)
	}
	if err := checkAssignmentMediaReferences(ctx, v, db); err != nil {
		return blocked, safeError(ctx, err)
	}
	r := AssignmentMediaCopyReport{Status: "validated", References: len(v.config.Files), SubmissionReferencesVerified: true}
	for _, f := range v.config.Files {
		if f.Disposition == "hold" {
			r.Held++
			continue
		}
		if err := check(); err != nil {
			return blocked, safeError(ctx, err)
		}
		m := v.metadata(f)
		key := v.config.targetKey(f)
		if mode == "verify" {
			if verifyCopyBytes(ctx, target, key, m) != nil {
				return blocked, ErrConflict
			}
			r.TargetVerified++
			continue
		}
		object, err := source.OpenSource(ctx, f.SourceKey, f.SourceETag, f.SourceVersionID)
		if err != nil {
			return blocked, ErrSource
		}
		body, err := readCopySource(object, f)
		if err != nil {
			return blocked, err
		}
		r.SourceVerified++
		if mode == "validate" {
			continue
		}
		if err := check(); err != nil {
			return blocked, safeError(ctx, err)
		}
		err = verifyCopyBytes(ctx, target, key, m)
		if err == nil {
			r.Reused++
			r.TargetVerified++
			continue
		}
		if !errors.Is(err, media.ErrNotFound) {
			return blocked, ErrConflict
		}
		if err := target.Put(ctx, key, m, bytes.NewReader(body)); err != nil {
			return blocked, ErrUnavailable
		}
		if err := verifyCopyBytes(ctx, target, key, m); err != nil {
			return blocked, ErrConflict
		}
		r.Copied++
		r.CopiedBytes += m.SizeBytes
		r.TargetVerified++
	}
	if err := checkAssignmentMediaReferences(ctx, v, db); err != nil {
		return blocked, safeError(ctx, err)
	}
	if mode == "copy" {
		r.Status = "assignment_media_copied"
	}
	if mode == "verify" {
		r.Status = "assignment_media_verified"
	}
	r.SelectedObjectsVerified = len(v.config.Files) > 0 && r.Held == 0 && r.TargetVerified == len(v.config.Files)
	return r, nil
}
func readCopySource(object media.SourceObject, f AssignmentMediaDecision) ([]byte, error) {
	if object.Body == nil {
		return nil, ErrSource
	}
	defer object.Body.Close()
	if object.SizeBytes != f.SizeBytes || object.ContentType != f.SourceContentType || object.ETag != f.SourceETag || f.SourceVersionID != "" && object.VersionID != f.SourceVersionID {
		return nil, ErrSource
	}
	body, err := io.ReadAll(io.LimitReader(object.Body, f.SizeBytes+1))
	if err != nil || int64(len(body)) != f.SizeBytes {
		return nil, ErrSource
	}
	h := sha256.Sum256(body)
	if hex.EncodeToString(h[:]) != f.SHA256 {
		return nil, ErrSource
	}
	contentType, err := academy.ValidateLegacyAssignmentDocument(f.Filename, body)
	if err != nil || contentType != f.ContentType {
		return nil, ErrSource
	}
	return body, nil
}
func verifyCopyBytes(ctx context.Context, target media.Storage, key string, m media.Metadata) error {
	body, err := target.Open(ctx, key, m)
	if err != nil {
		return err
	}
	if body == nil {
		return media.ErrMismatch
	}
	defer body.Close()
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(body, m.SizeBytes+1))
	if err != nil || n != m.SizeBytes || hex.EncodeToString(h.Sum(nil)) != m.SHA256 {
		return media.ErrMismatch
	}
	return nil
}
