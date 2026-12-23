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
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/media"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
	"github.com/google/uuid"
)

const AssignmentMediaBindingScope = "academy_assignment_media_binding"

type AssignmentMediaBindingReview struct {
	Config
	TargetSchemaVersion int       `json:"target_schema_version"`
	ReviewedAt          time.Time `json:"reviewed_at"`
	StagingIntentSHA256 string    `json:"staging_intent_sha256"`
}
type VerifiedAssignmentMediaBinding struct {
	config   AssignmentMediaBindingReview
	staging  VerifiedAssignmentMedia
	digest   [32]byte
	verified bool
}

func (VerifiedAssignmentMediaBinding) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED HISTORICAL MEDIA BINDING]")
}
func VerifyAssignmentMediaBinding(raw, sig, staged, stageSig []byte, key ed25519.PublicKey, now time.Time) (VerifiedAssignmentMediaBinding, error) {
	if len(raw) == 0 || len(raw) > MaxConfigBytes || len(key) != ed25519.PublicKeySize || len(sig) != ed25519.SignatureSize || !ed25519.Verify(key, raw, sig) || !uniqueFields(raw) {
		return VerifiedAssignmentMediaBinding{}, ErrConfig
	}
	p, err := verifyAssignmentMedia(staged, stageSig, key, now, true)
	if err != nil {
		return VerifiedAssignmentMediaBinding{}, err
	}
	v := VerifiedAssignmentMediaBinding{staging: p, verified: true}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&v.config) != nil || d.Decode(new(any)) != io.EOF || v.validate(now) != nil {
		return VerifiedAssignmentMediaBinding{}, ErrConfig
	}
	intent := v.config
	intent.ExpiresAt = time.Time{}
	canonical, _ := json.Marshal(intent)
	v.digest = sha256.Sum256(append([]byte("kybern-v1/assignment-file-binding/v1\x00"), canonical...))
	return v, nil
}
func (v VerifiedAssignmentMediaBinding) validate(now time.Time) error {
	c, p := v.config, v.staging.config
	b := c.Config
	b.Scope = Scope
	b.Version = 1
	if !v.verified || !v.staging.proofOnly || v.staging.validate(now) != nil || p.Version != 2 || b.validate(now) != nil || c.Scope != AssignmentMediaBindingScope || c.Version != 1 && c.Version != 2 || c.BatchSize != 0 || c.TargetSchemaVersion != AcademyApplyTargetVersion || c.StagingIntentSHA256 != hex.EncodeToString(v.staging.digest[:]) || !c.ReviewedAt.After(p.ReviewedAt) || c.ReviewedAt.After(now) || !c.ReviewedAt.Before(c.ExpiresAt) || c.RunID == p.RunID || c.RunID == p.ParentRunID || c.SourceCommit != p.SourceCommit || c.MigrationTree != p.MigrationTree || c.Namespace != p.Namespace || c.SourceDatabase != p.SourceDatabase || c.TargetDatabase != p.TargetDatabase || c.SourceSHA256 != p.SourceSHA256 || c.SourceRows != p.SourceRows || !c.CutoverAt.Equal(p.CutoverAt) {
		return ErrConfig
	}
	return nil
}

type AssignmentMediaBindingReport struct {
	Status                string `json:"status"`
	Held                  int    `json:"held"`
	Verified              int    `json:"verified"`
	Bound                 int    `json:"bound"`
	Replayed              int    `json:"replayed"`
	Compared              int    `json:"compared"`
	TargetWritten         bool   `json:"target_written"`
	SelectedFilesBound    bool   `json:"selected_files_bound"`
	FullMigrationComplete bool   `json:"full_migration_complete"`
}

func RunAssignmentMediaBinding(ctx context.Context, v VerifiedAssignmentMediaBinding, targetURL, mode string, boundary MediaCopyBoundary, target media.Storage) (AssignmentMediaBindingReport, error) {
	blocked := AssignmentMediaBindingReport{Status: "blocked"}
	if v.validate(time.Now()) != nil || boundary != v.staging.config.boundary() || target == nil || mode != "validate" && mode != "bind" && mode != "reconcile" || mode != "validate" && v.config.Version != 2 {
		return blocked, ErrConfig
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	db, err := database.Open(ctx, targetURL)
	if err != nil {
		return blocked, ErrUnavailable
	}
	defer db.Close()
	checkAuthority := func(tx database.Transaction) error {
		if v.validate(time.Now()) != nil {
			return ErrConfig
		}
		for _, p := range []string{identity.PermissionImportLegacyPrincipals, PermissionApplyLearningHistory, academy.PermissionAssignmentManage} {
			if err := checkTargetPermission(ctx, tx, v.config.Config, p); err != nil {
				return err
			}
		}
		return nil
	}
	check := func(tx database.Transaction) error {
		if err := checkAuthority(tx); err != nil {
			return err
		}
		return inspectAssignmentMediaReferences(ctx, tx, v.staging.config)
	}
	readCheck := func(verifyReferences bool) error {
		return db.WithinTransaction(ctx, func(tx database.Transaction) error {
			if _, err := tx.Exec(ctx, `SET TRANSACTION ISOLATION LEVEL REPEATABLE READ READ ONLY;SET LOCAL statement_timeout='10s'`); err != nil {
				return ErrUnavailable
			}
			if verifyReferences {
				return check(tx)
			}
			return checkAuthority(tx)
		})
	}
	if err := readCheck(true); err != nil {
		return blocked, safeError(ctx, err)
	}
	r := AssignmentMediaBindingReport{Status: "validated"}
	var decisions []AssignmentMediaDecision
	for _, f := range v.staging.config.Files {
		if f.Disposition == "hold" {
			r.Held++
			continue
		}
		if err := readCheck(false); err != nil {
			return blocked, safeError(ctx, err)
		}
		m := v.staging.metadata(f)
		body, err := target.Open(ctx, v.staging.config.targetKey(f), m)
		if err != nil || body == nil {
			return blocked, ErrConflict
		}
		data, e := io.ReadAll(io.LimitReader(body, m.SizeBytes+1))
		_ = body.Close()
		h := sha256.Sum256(data)
		typ, typeErr := academy.ValidateLegacyAssignmentDocument(m.Filename, data)
		if e != nil || int64(len(data)) != m.SizeBytes || hex.EncodeToString(h[:]) != m.SHA256 || typeErr != nil || typ != m.ContentType {
			return blocked, ErrConflict
		}
		decisions = append(decisions, f)
		r.Verified++
	}
	if len(decisions) == 0 && mode != "validate" {
		return blocked, ErrConfig
	}
	err = db.WithinTransaction(ctx, func(tx database.Transaction) error {
		if mode != "bind" {
			if _, err := tx.Exec(ctx, `SET TRANSACTION ISOLATION LEVEL REPEATABLE READ READ ONLY`); err != nil {
				return ErrUnavailable
			}
		}
		if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout='3s';SET LOCAL statement_timeout='15s'`); err != nil {
			return ErrUnavailable
		}
		if mode == "bind" {
			var locked bool
			if tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(730003,19)`).Scan(&locked) != nil {
				return ErrUnavailable
			}
			if !locked {
				return ErrBusy
			}
			if identity.LockMigrationAuthorization(ctx, tx) != nil {
				return ErrUnavailable
			}
			if _, err := tx.Exec(ctx, `LOCK TABLE academy.legacy_assignment_results,academy.legacy_assignment_files,shared.legacy_id_mappings IN SHARE ROW EXCLUSIVE MODE`); err != nil {
				return ErrUnavailable
			}
		}
		if err := check(tx); err != nil {
			return err
		}
		journal := migration.NewImportJournal(tx)
		intent := migration.ImportIntent{RunID: v.config.RunID, Scope: AssignmentMediaBindingScope, Digest: v.digest, SourceRows: int64(len(decisions)), BatchSize: max(1, len(decisions))}
		progress := migration.ImportProgress{}
		if mode == "bind" {
			progress, err = journal.Start(ctx, intent)
		} else if mode == "reconcile" {
			progress, err = journal.Inspect(ctx, intent)
		}
		if err != nil {
			return journalError(err)
		}
		if progress.Processed != 0 && !progress.Completed || mode == "reconcile" && !progress.Completed || progress.Completed && progress.Processed != int64(len(decisions)) {
			return ErrConflict
		}
		registry := migration.NewLegacyIDRepository(tx)
		for _, decision := range decisions {
			var resultID string
			if tx.QueryRow(ctx, `SELECT id::text FROM academy.legacy_assignment_results WHERE source_id=$1::uuid AND import_run_id=$2::uuid`, decision.ResultSourceID, v.staging.config.ParentRunID).Scan(&resultID) != nil {
				return ErrTarget
			}
			f := academy.LegacyAssignmentFile{ID: uuid.NewSHA1(uuid.MustParse(v.staging.config.RunID), []byte("historical-file/"+decision.reference())).String(), ResultID: resultID, Position: decision.Position, SourceKey: decision.SourceKey, Bucket: v.staging.config.TargetBucket, ObjectKey: v.staging.config.targetKey(decision), Filename: decision.Filename, ContentType: decision.ContentType, SizeBytes: decision.SizeBytes, SHA256: decision.SHA256, CopyRunID: v.staging.config.RunID, CopyIntentDigest: v.staging.digest, BindingRunID: v.config.RunID, BindingIntentDigest: v.digest, BoundByUserID: academy.UserID(v.config.ActorID)}
			mapping := migration.LegacyIDMappingRequest{Key: migration.LegacyIDKey{SourceSystem: "kybern_v1", SourceEntity: "assignment_files", SourceID: decision.ResultSourceID + ":" + fmt.Sprint(decision.Position), TargetEntity: "academy.legacy_assignment_files"}, TargetID: f.ID, Method: migration.LegacyIDMappingSynthetic, CreatedByRunID: v.config.RunID}
			if progress.Completed {
				stored, err := registry.Lookup(ctx, mapping.Key)
				if err != nil || stored.LegacyIDMappingRequest != mapping {
					return ErrConflict
				}
				ok, err := academy.InspectLegacyAssignmentFile(ctx, tx, f)
				if err != nil || !ok {
					return ErrConflict
				}
				r.Compared++
				continue
			}
			var present bool
			if tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM academy.legacy_assignment_files WHERE id=$1::uuid OR (result_id=$2::uuid AND position=$3) OR object_key=$4) OR EXISTS(SELECT 1 FROM shared.legacy_id_mappings WHERE source_system='kybern_v1' AND source_entity_type='assignment_files' AND source_id=$5 AND target_entity_type='academy.legacy_assignment_files')`, f.ID, f.ResultID, f.Position, f.ObjectKey, mapping.Key.SourceID).Scan(&present) != nil {
				return ErrUnavailable
			}
			if present {
				return ErrConflict
			}
			if mode == "bind" {
				if err := academy.ImportLegacyAssignmentFile(ctx, tx, f); err != nil {
					return ErrConflict
				}
				if _, err := registry.Resolve(ctx, mapping); err != nil {
					return ErrConflict
				}
			}
		}
		var count int
		if tx.QueryRow(ctx, `SELECT count(*) FROM shared.legacy_id_mappings WHERE created_by_run_id=$1::uuid`, v.config.RunID).Scan(&count) != nil {
			return ErrUnavailable
		}
		if mode == "validate" && count != 0 || mode != "validate" && count != len(decisions) {
			return ErrConflict
		}
		if mode == "bind" && !progress.Completed {
			if _, err := journal.Advance(ctx, v.config.RunID, progress, int64(len(decisions)), 0); err != nil {
				return journalError(err)
			}
			if err := journal.Complete(ctx, v.config.RunID); err != nil {
				return journalError(err)
			}
			r.Bound = len(decisions)
			r.TargetWritten = true
			r.Status = "assignment_files_bound"
		} else if progress.Completed {
			r.Replayed = len(decisions)
			r.Status = "assignment_files_match"
		}
		r.SelectedFilesBound = mode != "validate" && r.Held == 0 && len(decisions) == len(v.staging.config.Files)
		return check(tx)
	})
	if err != nil {
		return blocked, safeError(ctx, err)
	}
	return r, nil
}
