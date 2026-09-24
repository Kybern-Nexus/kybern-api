package academy

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"errors"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const PermissionRecordMigrationApproval = "academy.legacy_approval.record"

// ReadMigrationApproval returns immutable evidence, not authorization to write.
func ReadMigrationApproval(ctx context.Context, tx database.Transaction, runID string) (raw, signature, key []byte, err error) {
	if tx == nil || validateUserID("run_id", UserID(runID)) != nil {
		return nil, nil, nil, ErrInvalidModel
	}
	err = tx.QueryRow(ctx, `SELECT review_bytes,signature,review_key FROM academy.migration_approvals WHERE run_id=$1::uuid`, runID).Scan(&raw, &signature, &key)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrAdministrationConflict
	} else if err != nil {
		err = ErrAcademyRepositoryFailure
	}
	return
}

// RecordMigrationApproval stores the exact verified attestation. The caller must
// validate its business meaning and hold current authorization stable. A receipt
// is neither a course assignment nor authority for subsequent catalogue writes.
func RecordMigrationApproval(ctx context.Context, tx database.Transaction, runID string, actor UserID, approvedAt time.Time, raw, signature, key []byte) (bool, error) {
	parsed, err := uuid.Parse(runID)
	if tx == nil || err != nil || parsed == uuid.Nil || parsed.String() != runID || validateUserID("actor", actor) != nil || approvedAt.IsZero() || len(raw) == 0 || len(raw) > 2097152 || len(key) != ed25519.PublicKeySize || len(signature) != ed25519.SignatureSize || !ed25519.Verify(key, raw, signature) {
		return false, ErrInvalidModel
	}
	approvedAt = approvedAt.Truncate(time.Microsecond)
	result, err := tx.Exec(ctx, `INSERT INTO academy.migration_approvals(run_id,actor_id,approved_at,review_bytes,signature,review_key) VALUES($1::uuid,$2::uuid,$3,$4,$5,$6) ON CONFLICT(run_id) DO NOTHING`, runID, actor, approvedAt, raw, signature, key)
	if err != nil {
		return false, ErrAcademyRepositoryFailure
	}
	if result.RowsAffected() == 1 {
		return true, nil
	}
	var storedRaw, storedSig, storedKey []byte
	var storedActor string
	var storedAt time.Time
	err = tx.QueryRow(ctx, `SELECT actor_id::text,approved_at,review_bytes,signature,review_key FROM academy.migration_approvals WHERE run_id=$1::uuid`, runID).Scan(&storedActor, &storedAt, &storedRaw, &storedSig, &storedKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, ErrAdministrationConflict
	}
	if err != nil {
		return false, ErrAcademyRepositoryFailure
	}
	if storedActor != string(actor) || !storedAt.Equal(approvedAt) || !bytes.Equal(storedRaw, raw) || !bytes.Equal(storedSig, signature) || !bytes.Equal(storedKey, key) {
		return false, ErrAdministrationConflict
	}
	return false, nil
}
