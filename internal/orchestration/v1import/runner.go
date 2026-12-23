package v1import

import (
	"context"
	"crypto/sha256"
	"errors"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/consulting"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
	"github.com/google/uuid"
)

// Report contains counts and bounded reasons only. No submitted values, source
// identifiers, digests, tokens, or database errors are included in runtime logs.
type Report struct {
	RunID                 string           `json:"run_id"`
	Scope                 string           `json:"scope"`
	Status                string           `json:"status"`
	FullMigrationComplete bool             `json:"full_migration_complete"`
	Extracted             int64            `json:"extracted"`
	Validated             int64            `json:"validated"`
	Inserted              int64            `json:"inserted"`
	Replayed              int64            `json:"replayed"`
	Resumed               int64            `json:"resumed"`
	Processed             int64            `json:"processed"`
	CommittedBatches      int64            `json:"committed_batches"`
	Quarantined           int64            `json:"quarantined"`
	FirstInvalidOrdinal   int64            `json:"first_invalid_ordinal,omitempty"`
	Reasons               map[string]int64 `json:"reasons"`
}

// Run rescans a pinned source snapshot on every invocation. Version 1 is a
// whole-stage transaction; version 2 commits bounded batches and resumes from
// durable receipts. apply=false uses a read-only target transaction.
func Run(ctx context.Context, verified VerifiedConfig, sourceURL, targetURL string, apply bool) (Report, error) {
	report := Report{Scope: Scope, Status: "blocked", Reasons: map[string]int64{}}
	config := verified.config
	if !verified.verified || config.validate(time.Now()) != nil {
		return report, ErrConfig
	}
	report.RunID = config.RunID
	conn, source, sourceName, err := openSource(ctx, sourceURL)
	if err != nil {
		return report, err
	}
	defer conn.Close(context.Background())
	defer source.Rollback(context.Background())
	if sourceName != config.SourceDatabase {
		return report, ErrSource
	}
	// Validate every row and the signed digest before the target can be changed.
	snapshot, err := scanContacts(ctx, source, func(row contact, ordinal int64) error {
		_, _, reason := transform(config, row)
		if reason != "" {
			report.Quarantined++
			report.Reasons[reason]++
			if report.FirstInvalidOrdinal == 0 {
				report.FirstInvalidOrdinal = ordinal
			}
		} else {
			report.Validated++
		}
		return nil
	})
	report.Extracted = snapshot.Rows
	if err != nil {
		return report, err
	}
	if !snapshot.matchesPin(config) || snapshot.Rows != config.SourceRows || snapshot.SHA256 != config.SourceSHA256 {
		return report, ErrSource
	}
	if report.Quarantined > 0 {
		return report, ErrInvalidRow
	}
	if targetURL == "" {
		return report, ErrTarget
	}
	target, err := database.Open(ctx, targetURL)
	if err != nil {
		return report, ErrUnavailable
	}
	defer target.Close()
	if apply && config.Version == 2 {
		return runBatches(ctx, source, target, config, report)
	}
	var inserted, replayed int64
	err = target.WithinTransaction(ctx, func(tx database.Transaction) error {
		if !apply {
			if _, err := tx.Exec(ctx, `SET TRANSACTION READ ONLY`); err != nil {
				return ErrUnavailable
			}
		}
		if err := checkTarget(ctx, tx, config); err != nil {
			return err
		}
		if !apply {
			return nil
		}
		var locked bool
		// Stage-wide lock also serializes distinct run IDs/namespaces importing
		// the same contacts into one target, preventing concurrent drift.
		if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(730003,1)`).Scan(&locked); err != nil {
			return ErrUnavailable
		}
		if !locked {
			return ErrBusy
		}
		registry := migration.NewLegacyIDRepository(tx)
		_, err := scanContacts(ctx, source, func(row contact, _ int64) error {
			if !config.ExpiresAt.After(time.Now()) {
				return ErrConfig
			}
			lead, key, reason := transform(config, row)
			if reason != "" {
				return ErrInvalidRow
			}
			resolved, err := registry.Resolve(ctx, migration.LegacyIDMappingRequest{Key: key, TargetID: string(lead.ID), Method: migration.LegacyIDMappingGenerated, CreatedByRunID: config.RunID})
			if errors.Is(err, migration.ErrLegacyIDMappingConflict) {
				return ErrConflict
			}
			if err != nil {
				return ErrUnavailable
			}
			result, err := consulting.ImportLead(ctx, tx, lead)
			if errors.Is(err, consulting.ErrIdempotencyConflict) {
				return ErrConflict
			}
			if err != nil {
				return ErrUnavailable
			}
			// An existing mapping without its target (or vice versa) is an
			// inconsistent import, never silently repaired by a replay.
			if resolved.Replayed != result.Replayed {
				return ErrConflict
			}
			if result.Replayed {
				replayed++
			} else {
				inserted++
			}
			return nil
		})
		if err != nil {
			return err
		}
		var totalMappings int64
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM shared.legacy_id_mappings
			WHERE source_system='kybern_v1' AND source_entity_type='contacts'
			AND target_entity_type='consulting.leads'`).Scan(&totalMappings); err != nil {
			return ErrUnavailable
		}
		if totalMappings != config.SourceRows {
			return ErrConflict
		}
		return checkTarget(ctx, tx, config)
	})
	if err != nil {
		return report, safeError(ctx, err)
	}
	if apply {
		report.Inserted = inserted
		report.Replayed = replayed
		report.Processed = inserted + replayed
		report.Status = "stage_completed"
	} else {
		report.Status = "validated"
	}
	return report, nil
}

func checkTarget(ctx context.Context, tx database.Transaction, config Config) error {
	return checkTargetPermission(ctx, tx, config, consulting.PermissionLeadManage)
}

func checkTargetPermission(ctx context.Context, tx database.Transaction, config Config, permission string) error {
	var name string
	var version int
	var dirty bool
	if err := tx.QueryRow(ctx, `SELECT current_database(),version,dirty FROM public.schema_migrations`).Scan(&name, &version, &dirty); err != nil {
		return ErrTarget
	}
	// The reviewed operational baseline includes role-scoped invitations. Keep exact target
	// compatibility rather than accepting arbitrary later/dirty schemas.
	if name != config.TargetDatabase || !rehearsalDatabase(name) || dirty || version != AcademyApplyTargetVersion {
		return ErrTarget
	}
	authorization, err := identity.NewPostgreSQLAuthorizationService(tx)
	if err != nil {
		return ErrTarget
	}
	allowed, err := authorization.HasPermission(ctx, identity.UserID(config.ActorID), permission)
	if err != nil || !allowed {
		return ErrTarget
	}
	if !config.ExpiresAt.After(time.Now()) {
		return ErrConfig
	}
	return nil
}

func transform(config Config, row contact) (consulting.Lead, migration.LegacyIDKey, string) {
	key := migration.LegacyIDKey{SourceSystem: "kybern_v1", SourceEntity: "contacts", SourceID: row.ID, TargetEntity: "consulting.leads"}
	if key.Validate() != nil {
		return consulting.Lead{}, key, "invalid_source_id"
	}
	if row.CreatedAt == nil || row.CreatedAt.IsZero() || row.CreatedAt.After(config.CutoverAt) {
		return consulting.Lead{}, key, "invalid_timestamp"
	}
	name := "kybern-v1/contacts/consulting.leads/v1\x00" + row.ID
	id := uuid.NewSHA1(uuid.MustParse(config.Namespace), []byte(name)).String()
	submission := sha256.Sum256([]byte("kybern-v1/contacts/submission/v1\x00" + config.Namespace + "\x00" + row.ID))
	lead, err := consulting.NewLead(consulting.LeadID(id), consulting.SubmitLeadInput{
		FirstName: stringValue(row.FirstName), LastName: stringValue(row.LastName), Email: stringValue(row.Email),
		Company: stringValue(row.Company), Role: stringValue(row.Role), Message: stringValue(row.Message), Submission: submission,
	}, *row.CreatedAt)
	if err != nil {
		return consulting.Lead{}, key, "invalid_contact"
	}
	return lead, key, ""
}

func stringValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func safeError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	for _, known := range []error{ErrConfig, ErrSource, ErrTarget, ErrConflict, ErrInvalidRow, ErrBusy, ErrArchive, ErrFinancialArtifacts} {
		if errors.Is(err, known) {
			return known
		}
	}
	return ErrUnavailable
}
