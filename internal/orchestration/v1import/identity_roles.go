package v1import

import (
	"context"
	"errors"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
)

// RunIdentityRoles never imports accounts or creates a role/permission catalogue.
// Both modes require the separate grant authority, not only account import.
func RunIdentityRoles(ctx context.Context, verified VerifiedIdentityRoles, sourceURL, targetURL string, apply bool) (Report, error) {
	report := Report{Scope: IdentityRolesScope, Status: "blocked", Reasons: map[string]int64{}}
	c := verified.config
	if !verified.verified || c.validate(time.Now()) != nil {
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
	preview := IdentityReviewReport{Reasons: map[string]int64{}}
	principals := preparePrincipals(c.principalConfig(), accounts, &preview)
	clear(accounts)
	defer clear(principals)
	if len(preview.Reasons) > 0 {
		return report, ErrConfig
	}
	if targetURL == "" {
		return report, ErrTarget
	}
	target, err := database.Open(ctx, targetURL)
	if err != nil {
		return report, ErrUnavailable
	}
	defer target.Close()
	check := func(tx database.Transaction) error { return checkRoleAuthority(ctx, tx, c) }
	prerequisite := func(tx database.Transaction) error {
		for _, p := range principals {
			replay, err := identity.CheckLegacyPrincipal(ctx, tx, p.model)
			if err != nil {
				return identityImportError(err)
			}
			if !replay {
				return ErrConflict
			}
			if err := checkIdentityMappings(ctx, tx, c.principalConfig(), p, true, false); err != nil {
				return err
			}
		}
		return nil
	}
	if !apply {
		err = target.WithinTransaction(ctx, func(tx database.Transaction) error {
			if _, err := tx.Exec(ctx, `SET TRANSACTION ISOLATION LEVEL REPEATABLE READ,READ ONLY`); err != nil {
				return ErrUnavailable
			}
			if err := check(tx); err != nil {
				return err
			}
			if err := prerequisite(tx); err != nil {
				return err
			}
			for _, r := range c.Assignments {
				existed, err := identity.CheckLegacyRoleGrant(ctx, tx, c.grant(r))
				if err != nil {
					return identityImportError(err)
				}
				if err := checkRoleMapping(ctx, tx, c.mapping(r), existed, false); err != nil {
					return err
				}
				report.Validated++
			}
			return check(tx)
		})
		if err != nil {
			return report, safeError(ctx, err)
		}
		report.Status = "validated"
		return report, nil
	}
	// Shares the principal import lock to prevent concurrent prerequisite writes.
	locked, err := target.WithAdvisoryLock(ctx, 730003, 2, func(session *database.LockedSession) error {
		var progress migration.ImportProgress
		if err := session.WithinTransaction(ctx, func(tx database.Transaction) error {
			if err := check(tx); err != nil {
				return err
			}
			if err := prerequisite(tx); err != nil {
				return err
			}
			var err error
			progress, err = migration.NewImportJournal(tx).Start(ctx, migration.ImportIntent{RunID: c.RunID, Scope: IdentityRolesScope, Digest: c.intentDigest(), SourceRows: int64(len(c.Assignments)), BatchSize: c.BatchSize})
			return journalError(err)
		}); err != nil {
			return err
		}
		report.Status = "interrupted"
		report.Processed = progress.Processed
		report.CommittedBatches = progress.BatchNumber
		resumeThrough := progress.Processed
		for start := 0; start < len(c.Assignments); start += c.BatchSize {
			end := min(start+c.BatchSize, len(c.Assignments))
			resume := int64(end) <= resumeThrough
			var inserted, replayed int64
			next := progress
			if err := session.WithinTransaction(ctx, func(tx database.Transaction) error {
				if err := check(tx); err != nil {
					return err
				}
				for _, r := range c.Assignments[start:end] {
					var exists bool
					var err error
					if resume {
						exists, err = identity.CheckLegacyRoleGrant(ctx, tx, c.grant(r))
					} else {
						exists, err = identity.ImportLegacyRoleGrant(ctx, tx, c.grant(r))
					}
					if err != nil {
						return identityImportError(err)
					}
					if resume && !exists {
						return ErrConflict
					}
					if err := checkRoleMapping(ctx, tx, c.mapping(r), exists, !resume); err != nil {
						return err
					}
					if exists {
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
				return check(tx)
			}); err != nil {
				return err
			}
			if resume {
				report.Resumed += int64(end - start)
			} else {
				progress = next
				report.Inserted += inserted
				report.Replayed += replayed
				report.Processed = progress.Processed
				report.CommittedBatches = progress.BatchNumber
			}
		}
		return session.WithinTransaction(ctx, func(tx database.Transaction) error {
			if err := check(tx); err != nil {
				return err
			}
			var count int64
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM shared.legacy_id_mappings WHERE source_system='kybern_v1' AND source_entity_type='identity_role_reviews' AND target_entity_type='auth.role_assignments'`).Scan(&count); err != nil {
				return ErrUnavailable
			}
			if count != int64(len(c.Assignments)) {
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

func checkRoleAuthority(ctx context.Context, tx database.Transaction, c IdentityRolesConfig) error {
	if err := checkTargetPermission(ctx, tx, c.Config, identity.PermissionImportLegacyRoles); err != nil {
		return err
	}
	permissions := map[string]bool{}
	for _, r := range c.Assignments {
		permission := identity.PermissionInviteInstructor
		if r.RoleKey == identity.PrivilegedRoleAdministrator {
			permission = identity.PermissionInviteAdministrator
		}
		permissions[permission] = true
	}
	for permission := range permissions {
		if err := checkTargetPermission(ctx, tx, c.Config, permission); err != nil {
			return err
		}
	}
	return nil
}

func checkRoleMapping(ctx context.Context, tx database.Transaction, request migration.LegacyIDMappingRequest, existed, write bool) error {
	registry := migration.NewLegacyIDRepository(tx)
	if write {
		result, err := registry.Resolve(ctx, request)
		if errors.Is(err, migration.ErrLegacyIDMappingConflict) {
			return ErrConflict
		}
		if err != nil {
			return ErrUnavailable
		}
		if result.Replayed != existed {
			return ErrConflict
		}
		return nil
	}
	value, err := registry.Lookup(ctx, request.Key)
	if errors.Is(err, migration.ErrLegacyIDMappingNotFound) {
		if existed {
			return ErrConflict
		}
		return nil
	}
	if err != nil {
		return ErrUnavailable
	}
	if !existed || value.TargetID != request.TargetID || value.Method != request.Method {
		return ErrConflict
	}
	return nil
}
