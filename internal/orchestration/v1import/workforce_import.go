package v1import

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"sort"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/orchestration/workforceaccess"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
	"github.com/Kybern-Nexus/kybern-api/internal/workforce"
)

func (c WorkforceRosterReview) intentDigest() [32]byte {
	c.ExpiresAt = time.Time{}
	raw, _ := json.Marshal(c)
	return sha256.Sum256(append([]byte("kybern/workforce-roster/intent/v2\x00"), raw...))
}

// ApplyWorkforceRoster uses a single bounded, atomic transaction. The signed
// version-1 preflight is never upgraded implicitly to permission to write.
func ApplyWorkforceRoster(ctx context.Context, v VerifiedWorkforceRoster, targetURL string) (WorkforceRosterReport, error) {
	report := WorkforceRosterReport{Scope: WorkforceRosterScope, Status: "blocked"}
	c := v.config
	if !v.verified || c.Version != 2 || c.validate(time.Now()) != nil {
		return report, ErrConfig
	}
	report.RunID = c.RunID
	if targetURL == "" {
		return report, ErrTarget
	}
	db, err := database.Open(ctx, targetURL)
	if err != nil {
		return report, ErrUnavailable
	}
	defer db.Close()
	guard := Config{ActorID: c.ActorID, TargetDatabase: c.TargetDatabase, ExpiresAt: c.ExpiresAt}
	check := func(tx database.Transaction) error {
		for _, p := range []string{identity.PermissionImportLegacyPrincipals, workforceaccess.PermissionManageMembers, workforceaccess.PermissionManageArmMemberships, workforce.PermissionImportLegacyRoster} {
			if err := checkTargetPermission(ctx, tx, guard, p); err != nil {
				return err
			}
		}
		return nil
	}
	var inserted, replayed, rows, arms int
	locked, err := db.WithAdvisoryLock(ctx, 730003, 4, func(session *database.LockedSession) error {
		return session.WithinTransaction(ctx, func(tx database.Transaction) error {
			if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout='5s'`); err != nil {
				return ErrUnavailable
			}
			if err := check(tx); err != nil {
				return err
			}
			journal := migration.NewImportJournal(tx)
			progress, err := journal.Start(ctx, migration.ImportIntent{RunID: c.RunID, Scope: WorkforceRosterScope, Digest: c.intentDigest(), SourceRows: int64(len(c.Members)), BatchSize: len(c.Members)})
			if err != nil {
				return journalError(err)
			}
			if progress.Processed != 0 && (!progress.Completed || progress.Processed != int64(len(c.Members))) {
				return ErrConflict
			}
			// Lock subject accounts in stable order before checking current state.
			members := append([]WorkforceMemberReview{}, c.Members...)
			sort.Slice(members, func(i, j int) bool { return members[i].UserID < members[j].UserID })
			eligible := map[string]bool{}
			for _, r := range members {
				imported, active, err := identity.LockLegacySubject(ctx, tx, identity.UserID(r.UserID))
				if err != nil {
					return ErrUnavailable
				}
				if !imported {
					return ErrConflict
				}
				eligible[r.UserID] = active
			}
			if err := workforce.LockLegacyRoster(ctx, tx); err != nil {
				return workforceImportError(err)
			}
			for _, r := range members {
				p := c.legacyMember(r)
				exists, err := workforce.CheckLegacyRosterMember(ctx, tx, p)
				if err != nil {
					return workforceImportError(err)
				}
				if progress.Completed && !exists {
					return ErrConflict
				}
				if !exists {
					if r.Status == workforce.MemberStatusActive && !eligible[r.UserID] {
						return ErrConflict
					}
					if _, err := workforce.ImportLegacyRosterMember(ctx, tx, p); err != nil {
						return workforceImportError(err)
					}
					inserted++
					rows += 1 + len(r.Arms)
				} else {
					replayed++
				}
				arms += len(r.Arms)
			}
			if !progress.Completed {
				if _, err := journal.Advance(ctx, c.RunID, progress, int64(inserted), int64(replayed)); err != nil {
					return journalError(err)
				}
				if err := journal.Complete(ctx, c.RunID); err != nil {
					return journalError(err)
				}
			}
			return check(tx)
		})
	})
	if err != nil {
		return report, safeError(ctx, err)
	}
	if !locked {
		return report, ErrBusy
	}
	report.Status = "stage_completed"
	report.Members = len(c.Members)
	report.ArmMemberships = arms
	report.RecordsWritten = rows
	report.ImportedMembers = inserted
	report.ReplayedMembers = replayed
	return report, nil
}

func workforceImportError(err error) error {
	if errors.Is(err, workforce.ErrConflict) || errors.Is(err, workforce.ErrInvalidModel) || errors.Is(err, workforce.ErrMemberNotFound) {
		return ErrConflict
	}
	return ErrUnavailable
}
