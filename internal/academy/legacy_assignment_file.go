package academy

import (
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"path"
	"strings"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/media"
)

type LegacyAssignmentFile struct {
	ID, ResultID                                                string
	Position                                                    int
	SourceKey, Bucket, ObjectKey, Filename, ContentType, SHA256 string
	SizeBytes                                                   int64
	CopyRunID                                                   string
	CopyIntentDigest                                            [32]byte
	BindingRunID                                                string
	BindingIntentDigest                                         [32]byte
	BoundByUserID                                               UserID
}

func (LegacyAssignmentFile) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED HISTORICAL FILE BINDING]")
}
func (f LegacyAssignmentFile) Validate() error {
	if !legacyUUID(f.ID) || !legacyUUID(f.ResultID) || f.Position < 1 || f.Position > 100 || len(f.SourceKey) < 1 || len(f.SourceKey) > 512 || len(f.Bucket) < 3 || len(f.Bucket) > 63 || len(f.ObjectKey) > 512 || !strings.HasPrefix(f.ObjectKey, "legacy-imports/") || path.Clean(f.ObjectKey) != f.ObjectKey || path.Base(f.Filename) != f.Filename || strings.Contains(f.Filename, "\\") || validateText("filename", f.Filename, true, 255) != nil || len(f.ContentType) < 1 || len(f.ContentType) > 100 || f.SizeBytes < 1 || f.SizeBytes > MaximumAssignmentFileBytes || !assignmentSHA256Pattern.MatchString(f.SHA256) || !legacyUUID(f.CopyRunID) || !legacyUUID(f.BindingRunID) || validateUserID("bound_by", f.BoundByUserID) != nil {
		return ErrInvalidModel
	}
	return nil
}
func (f LegacyAssignmentFile) Metadata() media.Metadata {
	return media.Metadata{Filename: f.Filename, ContentType: f.ContentType, SizeBytes: f.SizeBytes, SHA256: f.SHA256, MigrationRunID: f.CopyRunID, MigrationIntentSHA256: hex.EncodeToString(f.CopyIntentDigest[:])}
}
func ImportLegacyAssignmentFile(ctx context.Context, tx database.Transaction, f LegacyAssignmentFile) error {
	if tx == nil || f.Validate() != nil {
		return ErrInvalidModel
	}
	_, err := tx.Exec(ctx, `INSERT INTO academy.legacy_assignment_files(id,result_id,position,source_key,bucket,object_key,filename,content_type,size_bytes,sha256,copy_run_id,copy_intent_digest,binding_run_id,binding_intent_digest,bound_by_user_id) VALUES($1::uuid,$2::uuid,$3,$4,$5,$6,$7,$8,$9,$10,$11::uuid,$12,$13::uuid,$14,$15::uuid)`, f.ID, f.ResultID, f.Position, f.SourceKey, f.Bucket, f.ObjectKey, f.Filename, f.ContentType, f.SizeBytes, f.SHA256, f.CopyRunID, f.CopyIntentDigest[:], f.BindingRunID, f.BindingIntentDigest[:], f.BoundByUserID)
	return err
}
func InspectLegacyAssignmentFile(ctx context.Context, tx database.Transaction, f LegacyAssignmentFile) (bool, error) {
	if tx == nil || f.Validate() != nil {
		return false, ErrInvalidModel
	}
	var ok bool
	err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM academy.legacy_assignment_files WHERE id=$1::uuid AND result_id=$2::uuid AND position=$3 AND source_key=$4 AND bucket=$5 AND object_key=$6 AND filename=$7 AND content_type=$8 AND size_bytes=$9 AND sha256=$10 AND copy_run_id=$11::uuid AND copy_intent_digest=$12 AND binding_run_id=$13::uuid AND binding_intent_digest=$14 AND bound_by_user_id=$15::uuid)`, f.ID, f.ResultID, f.Position, f.SourceKey, f.Bucket, f.ObjectKey, f.Filename, f.ContentType, f.SizeBytes, f.SHA256, f.CopyRunID, f.CopyIntentDigest[:], f.BindingRunID, f.BindingIntentDigest[:], f.BoundByUserID).Scan(&ok)
	return ok, err
}
