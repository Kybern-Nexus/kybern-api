package v1import

import (
	"context"
	"errors"

	"github.com/Kybern-Nexus/kybern-api/internal/consulting"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
	"github.com/jackc/pgx/v5"
)

func runBatches(ctx context.Context, source pgx.Tx, target *database.Pool, config Config, report Report) (Report, error) {
	acquired, err := target.WithAdvisoryLock(ctx, 730003, 1, func(session *database.LockedSession) error {
		var progress migration.ImportProgress
		if err := session.WithinTransaction(ctx, func(tx database.Transaction) error {
			if err := checkTarget(ctx, tx, config); err != nil {
				return err
			}
			var err error
			progress, err = migration.NewImportJournal(tx).Start(ctx, migration.ImportIntent{
				RunID: config.RunID, Scope: config.Scope, Digest: config.intentDigest(), SourceRows: config.SourceRows, BatchSize: config.BatchSize,
			})
			return journalError(err)
		}); err != nil {
			return err
		}
		report.Status = "interrupted"
		report.Processed, report.CommittedBatches = progress.Processed, progress.BatchNumber
		resumeThrough := progress.Processed
		batch := make([]contact, 0, config.BatchSize)
		var ordinal int64
		flush := func() error {
			if len(batch) == 0 {
				return nil
			}
			resume := ordinal <= resumeThrough
			var inserted, replayed int64
			next := progress
			err := session.WithinTransaction(ctx, func(tx database.Transaction) error {
				if err := checkTarget(ctx, tx, config); err != nil {
					return err
				}
				for _, row := range batch {
					wasReplay, err := applyContact(ctx, tx, config, row, resume)
					if err != nil {
						return err
					}
					if wasReplay {
						replayed++
					} else {
						inserted++
					}
				}
				if !resume {
					var err error
					next, err = migration.NewImportJournal(tx).Advance(ctx, config.RunID, progress, inserted, replayed)
					if err != nil {
						return journalError(err)
					}
				}
				return checkTarget(ctx, tx, config)
			})
			if err != nil {
				return err
			}
			// Update counts only after PostgreSQL confirms COMMIT. An ambiguous
			// transport failure is resolved by reading the journal on the next run.
			if resume {
				report.Resumed += int64(len(batch))
			} else {
				progress = next
				report.Inserted += inserted
				report.Replayed += replayed
				report.Processed, report.CommittedBatches = progress.Processed, progress.BatchNumber
			}
			clear(batch)
			batch = batch[:0]
			return nil
		}
		_, err := scanContacts(ctx, source, func(row contact, position int64) error {
			ordinal = position
			batch = append(batch, row)
			if len(batch) == config.BatchSize {
				return flush()
			}
			return nil
		})
		if err != nil {
			return err
		}
		if err := flush(); err != nil {
			return err
		}
		return session.WithinTransaction(ctx, func(tx database.Transaction) error {
			if err := checkTarget(ctx, tx, config); err != nil {
				return err
			}
			var count int64
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM shared.legacy_id_mappings
				WHERE source_system='kybern_v1' AND source_entity_type='contacts' AND target_entity_type='consulting.leads'`).Scan(&count); err != nil {
				return ErrUnavailable
			}
			if count != config.SourceRows {
				return ErrConflict
			}
			return journalError(migration.NewImportJournal(tx).Complete(ctx, config.RunID))
		})
	})
	if err != nil {
		return report, safeError(ctx, err)
	}
	if !acquired {
		return report, ErrBusy
	}
	report.Status = "stage_completed"
	return report, nil
}

func applyContact(ctx context.Context, tx database.Transaction, config Config, row contact, verifyOnly bool) (bool, error) {
	lead, key, reason := transform(config, row)
	if reason != "" {
		return false, ErrInvalidRow
	}
	registry := migration.NewLegacyIDRepository(tx)
	if verifyOnly {
		stored, err := registry.Lookup(ctx, key)
		if errors.Is(err, migration.ErrLegacyIDMappingNotFound) {
			return false, ErrConflict
		}
		if err != nil {
			return false, ErrUnavailable
		}
		if stored.TargetID != string(lead.ID) || stored.Method != migration.LegacyIDMappingGenerated {
			return false, ErrConflict
		}
		_, err = consulting.VerifyImportedLead(ctx, tx, lead)
		return true, contactError(err)
	}
	resolved, err := registry.Resolve(ctx, migration.LegacyIDMappingRequest{Key: key, TargetID: string(lead.ID), Method: migration.LegacyIDMappingGenerated, CreatedByRunID: config.RunID})
	if errors.Is(err, migration.ErrLegacyIDMappingConflict) {
		return false, ErrConflict
	}
	if err != nil {
		return false, ErrUnavailable
	}
	result, err := consulting.ImportLead(ctx, tx, lead)
	if err != nil {
		return false, contactError(err)
	}
	if resolved.Replayed != result.Replayed {
		return false, ErrConflict
	}
	return result.Replayed, nil
}

func contactError(err error) error {
	if errors.Is(err, consulting.ErrIdempotencyConflict) {
		return ErrConflict
	}
	if err != nil {
		return ErrUnavailable
	}
	return nil
}

func journalError(err error) error {
	if errors.Is(err, migration.ErrImportJournalConflict) {
		return ErrConflict
	}
	if err != nil {
		return ErrUnavailable
	}
	return nil
}
