package v1import

import (
	"context"
	"errors"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
)

func identityReviewPermission(config IdentityReviewConfig) string {
	if config.Version == 2 {
		return identity.PermissionImportLegacyPrincipals
	}
	return identity.PermissionInviteAdministrator
}

// ApplyIdentity accepts only the explicitly signed version-2 write mode.
// Each bounded principal batch includes Identity receipts and legacy mappings.
func ApplyIdentity(ctx context.Context, verified VerifiedIdentityReview, sourceURL, targetURL string) (IdentityReviewReport, error) {
	report := IdentityReviewReport{Scope: IdentityScope, Status: "blocked", Reasons: map[string]int64{}}
	c := verified.config
	if !verified.verified || c.Version != 2 || c.validateReview(time.Now()) != nil {
		return report, ErrConfig
	}
	report.RunID = c.RunID
	conn, source, name, err := openSource(ctx, sourceURL)
	if err != nil {
		return report, err
	}
	defer conn.Close(context.Background())
	defer source.Rollback(context.Background())
	if name != c.SourceDatabase {
		return report, ErrSource
	}
	accounts, snapshot, err := readIdentityAccounts(ctx, source)
	report.Extracted = snapshot.Rows
	if err != nil {
		return report, err
	}
	if !snapshot.matchesPin(c) || snapshot.Rows != c.SourceRows || snapshot.SHA256 != c.SourceSHA256 {
		return report, ErrSource
	}
	principals := preparePrincipals(c, accounts, &report)
	clear(accounts)
	defer clear(principals)
	if len(report.Reasons) > 0 {
		return report, ErrIdentityReview
	}
	if targetURL == "" {
		return report, ErrTarget
	}
	target, err := database.Open(ctx, targetURL)
	if err != nil {
		return report, ErrUnavailable
	}
	defer target.Close()
	locked, err := target.WithAdvisoryLock(ctx, 730003, 2, func(session *database.LockedSession) error {
		var progress migration.ImportProgress
		if err := session.WithinTransaction(ctx, func(tx database.Transaction) error {
			if err := checkTargetPermission(ctx, tx, c.Config, identity.PermissionImportLegacyPrincipals); err != nil {
				return err
			}
			var err error
			progress, err = migration.NewImportJournal(tx).Start(ctx, migration.ImportIntent{RunID: c.RunID, Scope: IdentityScope, Digest: c.intentDigest(), SourceRows: int64(len(principals)), BatchSize: c.BatchSize})
			return journalError(err)
		}); err != nil {
			return err
		}
		report.Status = "interrupted"
		report.Processed = progress.Processed
		report.CommittedBatches = progress.BatchNumber
		resumeThrough := progress.Processed
		for start := 0; start < len(principals); start += c.BatchSize {
			end := min(start+c.BatchSize, len(principals))
			resume := int64(end) <= resumeThrough
			var inserted, replayed int64
			next := progress
			err := session.WithinTransaction(ctx, func(tx database.Transaction) error {
				if err := checkTargetPermission(ctx, tx, c.Config, identity.PermissionImportLegacyPrincipals); err != nil {
					return err
				}
				for _, principal := range principals[start:end] {
					var existed bool
					var err error
					if resume {
						existed, err = identity.CheckLegacyPrincipal(ctx, tx, principal.model)
					} else {
						existed, err = identity.ImportLegacyPrincipal(ctx, tx, principal.model)
					}
					if err != nil {
						return identityImportError(err)
					}
					if resume && !existed {
						return ErrConflict
					}
					if err := checkIdentityMappings(ctx, tx, c, principal, existed, !resume); err != nil {
						return err
					}
					if existed {
						replayed++
					} else {
						inserted++
					}
				}
				if !resume {
					var err error
					next, err = migration.NewImportJournal(tx).Advance(ctx, c.RunID, progress, inserted, replayed)
					if err != nil {
						return journalError(err)
					}
				}
				return checkTargetPermission(ctx, tx, c.Config, identity.PermissionImportLegacyPrincipals)
			})
			if err != nil {
				return err
			}
			if resume {
				report.Resumed += int64(end - start)
			} else {
				progress = next
				report.Imported += inserted
				report.Replayed += replayed
				report.Processed = progress.Processed
				report.CommittedBatches = progress.BatchNumber
			}
		}
		return session.WithinTransaction(ctx, func(tx database.Transaction) error {
			if err := checkTargetPermission(ctx, tx, c.Config, identity.PermissionImportLegacyPrincipals); err != nil {
				return err
			}
			var users, credentials int64
			if err := tx.QueryRow(ctx, `SELECT count(*) FILTER(WHERE target_entity_type='auth.users'),count(*) FILTER(WHERE target_entity_type='auth.credentials')
				FROM shared.legacy_id_mappings WHERE source_system='kybern_v1' AND source_entity_type IN ('users','students')`).Scan(&users, &credentials); err != nil {
				return ErrUnavailable
			}
			if users != c.SourceRows || credentials != report.BcryptSelected {
				return ErrConflict
			}
			return journalError(migration.NewImportJournal(tx).Complete(ctx, c.RunID))
		})
	})
	if err != nil {
		return report, safeError(ctx, err)
	}
	if !locked {
		return report, ErrBusy
	}
	report.Status = "stage_completed"
	return report, nil
}

func checkIdentityMappings(ctx context.Context, tx database.Transaction, c IdentityReviewConfig, p preparedPrincipal, existed, write bool) error {
	registry := migration.NewLegacyIDRepository(tx)
	requests := make([]migration.LegacyIDMappingRequest, 0, len(p.review.Sources)+1)
	for _, ref := range p.review.Sources {
		method := migration.LegacyIDMappingAlias
		if ref == p.review.Canonical {
			method = migration.LegacyIDMappingGenerated
		}
		requests = append(requests, migration.LegacyIDMappingRequest{Key: migration.LegacyIDKey{SourceSystem: "kybern_v1", SourceEntity: ref.Table, SourceID: ref.ID, TargetEntity: "auth.users"}, TargetID: string(p.model.User.ID), Method: method, CreatedByRunID: c.RunID})
	}
	if p.model.Credential != nil {
		ref := *p.review.CredentialSource
		requests = append(requests, migration.LegacyIDMappingRequest{Key: migration.LegacyIDKey{SourceSystem: "kybern_v1", SourceEntity: ref.Table, SourceID: ref.ID, TargetEntity: "auth.credentials"}, TargetID: string(p.model.Credential.ID), Method: migration.LegacyIDMappingGenerated, CreatedByRunID: c.RunID})
	}
	for _, request := range requests {
		if write {
			resolved, err := registry.Resolve(ctx, request)
			if errors.Is(err, migration.ErrLegacyIDMappingConflict) {
				return ErrConflict
			}
			if err != nil {
				return ErrUnavailable
			}
			if resolved.Replayed != existed {
				return ErrConflict
			}
		} else {
			stored, err := registry.Lookup(ctx, request.Key)
			if errors.Is(err, migration.ErrLegacyIDMappingNotFound) {
				if existed {
					return ErrConflict
				}
				continue
			}
			if err != nil {
				return ErrUnavailable
			}
			if !existed || stored.TargetID != request.TargetID || stored.Method != request.Method {
				return ErrConflict
			}
		}
	}
	return nil
}

func identityImportError(err error) error {
	if errors.Is(err, identity.ErrLegacyImportConflict) {
		return ErrConflict
	}
	if err != nil {
		return ErrUnavailable
	}
	return nil
}
