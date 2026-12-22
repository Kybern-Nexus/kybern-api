package academy

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/jackc/pgx/v5"
)

type HistoricalAssignmentFile struct {
	ID           string `json:"id"`
	Position     int    `json:"position"`
	Filename     string `json:"filename"`
	ContentType  string `json:"contentType"`
	SizeBytes    int64  `json:"sizeBytes"`
	DownloadPath string `json:"downloadPath"`
}
type verifiedHistoricalDownload struct {
	*bytes.Reader
	once    sync.Once
	release func()
}

func (d *verifiedHistoricalDownload) Close() error { d.once.Do(d.release); return nil }

func (s *LearningHistoryService) OpenHistoricalFile(ctx context.Context, actor UserID, resultID, fileID string) (io.ReadCloser, HistoricalAssignmentFile, error) {
	if validateUserID("actor_id", actor) != nil || !legacyUUID(resultID) || !legacyUUID(fileID) {
		return nil, HistoricalAssignmentFile{}, ErrInvalidModel
	}
	if s == nil || s.db == nil {
		return nil, HistoricalAssignmentFile{}, ErrAssignmentUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	var f LegacyAssignmentFile
	lookup := func() error {
		return s.db.WithinTransaction(ctx, func(tx database.Transaction) error {
			if _, err := tx.Exec(ctx, `SET TRANSACTION ISOLATION LEVEL REPEATABLE READ READ ONLY`); err != nil {
				return err
			}
			var copyDigest, bindingDigest []byte
			err := tx.QueryRow(ctx, `SELECT f.id::text,f.result_id::text,f.position,f.source_key,f.bucket,f.object_key,f.filename,f.content_type,f.size_bytes,f.sha256,f.copy_run_id::text,f.copy_intent_digest,f.binding_run_id::text,f.binding_intent_digest,f.bound_by_user_id::text FROM academy.legacy_assignment_files f JOIN academy.legacy_assignment_results a ON a.id=f.result_id JOIN academy.enrollments e ON e.id=a.enrollment_id AND e.user_id=a.user_id JOIN shared.import_completions done ON done.run_id=f.binding_run_id WHERE f.id=$1::uuid AND a.id=$2::uuid AND a.user_id=$3::uuid AND e.status IN('active','completed') AND e.payment_lock_id IS NULL`, fileID, resultID, actor).Scan(&f.ID, &f.ResultID, &f.Position, &f.SourceKey, &f.Bucket, &f.ObjectKey, &f.Filename, &f.ContentType, &f.SizeBytes, &f.SHA256, &f.CopyRunID, &copyDigest, &f.BindingRunID, &bindingDigest, &f.BoundByUserID)
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrAssignmentSubmissionNotFound
			}
			if err != nil {
				return err
			}
			if len(copyDigest) != 32 || len(bindingDigest) != 32 {
				return ErrAssignmentUnavailable
			}
			copy(f.CopyIntentDigest[:], copyDigest)
			copy(f.BindingIntentDigest[:], bindingDigest)
			return f.Validate()
		})
	}
	if err := lookup(); err != nil {
		if errors.Is(err, ErrAssignmentSubmissionNotFound) {
			return nil, HistoricalAssignmentFile{}, err
		}
		return nil, HistoricalAssignmentFile{}, ErrAssignmentUnavailable
	}
	if s.media == nil || s.mediaBucket != f.Bucket {
		return nil, HistoricalAssignmentFile{}, ErrAssignmentUnavailable
	}
	// Bound the aggregate cost of buffering before sending verified bytes.
	select {
	case s.downloadSlots <- struct{}{}:
	default:
		return nil, HistoricalAssignmentFile{}, ErrAssignmentUnavailable
	}
	release := func() { <-s.downloadSlots }
	handedOff := false
	defer func() {
		if !handedOff {
			release()
		}
	}()
	body, err := s.media.Open(ctx, f.ObjectKey, f.Metadata())
	if err != nil || body == nil {
		return nil, HistoricalAssignmentFile{}, ErrAssignmentUnavailable
	}
	data, err := io.ReadAll(io.LimitReader(body, f.SizeBytes+1))
	_ = body.Close()
	digest := sha256.Sum256(data)
	typ, typeErr := ValidateLegacyAssignmentDocument(f.Filename, data)
	if err != nil || int64(len(data)) != f.SizeBytes || hex.EncodeToString(digest[:]) != f.SHA256 || typeErr != nil || typ != f.ContentType {
		return nil, HistoricalAssignmentFile{}, ErrAssignmentUnavailable
	}
	// Reauthorize after storage I/O, before any response bytes are released.
	if err := lookup(); err != nil {
		if errors.Is(err, ErrAssignmentSubmissionNotFound) {
			return nil, HistoricalAssignmentFile{}, err
		}
		return nil, HistoricalAssignmentFile{}, ErrAssignmentUnavailable
	}
	handedOff = true
	return &verifiedHistoricalDownload{Reader: bytes.NewReader(data), release: release}, HistoricalAssignmentFile{ID: f.ID, Position: f.Position, Filename: f.Filename, ContentType: f.ContentType, SizeBytes: f.SizeBytes}, nil
}
