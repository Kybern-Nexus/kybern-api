package v1import

import (
	"context"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
)

// PendingApplicationReconciliationReport is an aggregate-only audit of one
// signed pending-application import run. It never repairs target records.
type PendingApplicationReconciliationReport struct {
	RunID                    string `json:"run_id"`
	Status                   string `json:"status"`
	ImportRunVerified        bool   `json:"import_run_verified"`
	ImportCompleted          bool   `json:"import_completed"`
	SourceSnapshotVerified   bool   `json:"source_snapshot_verified"`
	Decisions                int    `json:"decisions"`
	ImportedDecisions        int    `json:"imported_decisions"`
	HeldDecisions            int    `json:"held_decisions"`
	ApplicationSourceRows    int    `json:"application_source_rows"`
	ImportedApplications     int    `json:"imported_applications"`
	HeldApplications         int    `json:"held_applications"`
	WaitlistSourceRows       int    `json:"waitlist_source_rows"`
	ImportedWaitlistRows     int    `json:"imported_waitlist_rows"`
	HeldWaitlistRows         int    `json:"held_waitlist_rows"`
	ApplicationsCompared     int    `json:"applications_compared"`
	MatchingApplications     int    `json:"matching_applications"`
	ConflictingApplications  int    `json:"conflicting_applications"`
	ApplicationMappingRows   int64  `json:"application_mapping_rows"`
	ApplicationMappingsMatch bool   `json:"application_mappings_match"`
	TargetCompared           bool   `json:"target_compared"`
	TargetWritten            bool   `json:"target_written"`
	FullMigrationComplete    bool   `json:"full_migration_complete"`
}

// ReconcilePendingApplications verifies source identity, the immutable
// completed import journal, both legacy-ID mappings, and exact target graph
// content for each explicitly imported decision. Held source decisions are
// counted but never expected to have target application mappings.
func ReconcilePendingApplications(ctx context.Context, v VerifiedPendingApplications, sourceURL, targetURL string) (PendingApplicationReconciliationReport, error) {
	r := PendingApplicationReconciliationReport{RunID: v.config.RunID, Status: "blocked", Decisions: len(v.config.Decisions)}
	if v.validate(time.Now()) != nil {
		return r, ErrConfig
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	c := v.config
	source, stx, name, err := openSource(ctx, sourceURL)
	if err != nil {
		return r, err
	}
	defer source.Close(context.Background())
	defer stx.Rollback(context.Background())
	s, snapshot, err := readPendingSource(ctx, stx, name)
	if err != nil || name != c.SourceDatabase || !snapshot.matchesPin(c) || snapshot.Rows != c.SourceRows || snapshot.SHA256 != c.SourceSHA256 {
		return r, ErrSource
	}
	r.SourceSnapshotVerified = true
	graphs := make(map[string]academy.LegacyApplicationGraph, len(c.Decisions))
	for _, d := range c.Decisions {
		key := d.SourceTable + ":" + d.SourceID
		if _, ok := s.rows[key]; !ok {
			return r, ErrSource
		}
		if d.SourceTable == "cohort_applications" {
			r.ApplicationSourceRows++
		} else {
			r.WaitlistSourceRows++
		}
		if d.Disposition == "hold" {
			r.HeldDecisions++
			if d.SourceTable == "cohort_applications" {
				r.HeldApplications++
			} else {
				r.HeldWaitlistRows++
			}
			continue
		}
		if d.SourceTable == "cohort_applications" {
			r.ImportedApplications++
		} else {
			r.ImportedWaitlistRows++
		}
		g, _, e := pendingGraph(c, d, s)
		if e != nil {
			return r, e
		}
		graphs[key] = g
	}
	r.ImportedDecisions = len(graphs)
	db, err := database.Open(ctx, targetURL)
	if err != nil {
		return r, ErrUnavailable
	}
	defer db.Close()
	err = db.WithinTransaction(ctx, func(tx database.Transaction) error {
		if _, e := tx.Exec(ctx, `SET TRANSACTION ISOLATION LEVEL REPEATABLE READ, READ ONLY; SET LOCAL statement_timeout='10s'`); e != nil {
			return ErrUnavailable
		}
		if e := checkTargetPermission(ctx, tx, c.Config, PermissionApplyPendingApplications); e != nil {
			return e
		}
		progress, e := migration.NewImportJournal(tx).Inspect(ctx, migration.ImportIntent{RunID: c.RunID, Scope: PendingApplicationScope, Digest: v.digest, SourceRows: c.SourceRows, BatchSize: len(c.Decisions)})
		if e != nil || !progress.Completed || progress.Processed != c.SourceRows || progress.Inserted != int64(len(graphs)) || progress.Replayed != int64(r.HeldDecisions) {
			return ErrTarget
		}
		r.ImportRunVerified, r.ImportCompleted = true, true
		registry := migration.NewLegacyIDRepository(tx)
		if tx.QueryRow(ctx, `SELECT count(*) FROM shared.legacy_id_mappings WHERE created_by_run_id=$1::uuid AND target_entity_type IN ('academy.applications','academy.application_profiles')`, c.RunID).Scan(&r.ApplicationMappingRows) != nil {
			return ErrUnavailable
		}
		r.ApplicationMappingsMatch = r.ApplicationMappingRows == int64(2*len(graphs))
		if !r.ApplicationMappingsMatch {
			return ErrTarget
		}
		for _, d := range c.Decisions {
			if d.Disposition != "import" {
				continue
			}
			key := d.SourceTable + ":" + d.SourceID
			g := graphs[key]
			for _, mapping := range []migration.LegacyIDMappingRequest{
				{Key: migration.LegacyIDKey{SourceSystem: "kybern_v1", SourceEntity: d.SourceTable, SourceID: d.SourceID, TargetEntity: "academy.applications"}, TargetID: string(g.Application.ID), Method: migration.LegacyIDMappingSynthetic, CreatedByRunID: c.RunID},
				{Key: migration.LegacyIDKey{SourceSystem: "kybern_v1", SourceEntity: d.SourceTable, SourceID: d.SourceID, TargetEntity: "academy.application_profiles"}, TargetID: string(g.Profile.ID), Method: migration.LegacyIDMappingSynthetic, CreatedByRunID: c.RunID},
			} {
				stored, lookupErr := registry.Lookup(ctx, mapping.Key)
				if lookupErr != nil || stored.LegacyIDMappingRequest != mapping {
					r.ConflictingApplications++
					return ErrTarget
				}
			}
			matched, inspectErr := academy.InspectLegacyApplication(ctx, tx, g)
			r.ApplicationsCompared++
			if inspectErr != nil || !matched {
				r.ConflictingApplications++
				return ErrTarget
			}
			r.MatchingApplications++
		}
		return nil
	})
	if err != nil {
		return r, safeError(ctx, err)
	}
	// A review that was current at entry can expire while inspection waits on
	// target locks. Keep final success flags withheld until publication checks.
	if err := ctx.Err(); err != nil {
		return r, safeError(ctx, err)
	}
	if v.validate(time.Now()) != nil {
		return r, ErrConfig
	}
	if r.ApplicationSourceRows != r.ImportedApplications+r.HeldApplications || r.WaitlistSourceRows != r.ImportedWaitlistRows+r.HeldWaitlistRows {
		return r, ErrSource
	}
	r.TargetCompared = r.ApplicationMappingsMatch && r.ApplicationsCompared == len(graphs) && r.MatchingApplications == len(graphs)
	r.Status = "reconciled"
	return r, nil
}
