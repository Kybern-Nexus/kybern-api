package v1import

import (
	"context"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
)

// IdentityReadinessReport is aggregate-only and explicitly excludes delivery,
// actual password authentication, and authorization checks. Buckets are disjoint.
type IdentityReadinessReport struct {
	RunID                  string                        `json:"run_id"`
	Scope                  string                        `json:"scope"`
	Status                 string                        `json:"status"`
	FullMigrationComplete  bool                          `json:"full_migration_complete"`
	DeliveryVerified       bool                          `json:"delivery_verified"`
	AuthenticationVerified bool                          `json:"authentication_verified"`
	AuthorizationVerified  bool                          `json:"authorization_verified"`
	Observation            *IdentityReadinessObservation `json:"observation,omitempty"`
}

type IdentityReadinessObservation struct {
	ObservedAt             time.Time `json:"observed_at"`
	Principals             int64     `json:"principals"`
	Suspended              int64     `json:"suspended"`
	Deactivated            int64     `json:"deactivated"`
	VerificationRequired   int64     `json:"verification_required"`
	PasswordSetupRequired  int64     `json:"password_setup_required"`
	PasswordChangeRequired int64     `json:"password_change_required"`
	CredentialPresent      int64     `json:"credential_present"`
	ManualReviewRequired   int64     `json:"manual_review_required"`
}

// AuditIdentityReadiness audits a completed, signed version-2 principal run.
// Both databases are read-only. Historical intent/mappings are revalidated;
// the state counters come from CURRENT target records, not the old V1 review.
func AuditIdentityReadiness(ctx context.Context, verified VerifiedIdentityReview, sourceURL, targetURL string) (IdentityReadinessReport, error) {
	report := IdentityReadinessReport{Scope: IdentityScope, Status: "blocked"}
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
	if err != nil {
		return report, err
	}
	if !snapshot.matchesPin(c) || snapshot.Rows != c.SourceRows || snapshot.SHA256 != c.SourceSHA256 {
		return report, ErrSource
	}
	preview := IdentityReviewReport{Reasons: map[string]int64{}}
	principals := preparePrincipals(c, accounts, &preview)
	clear(accounts)
	defer clear(principals)
	if len(preview.Reasons) != 0 {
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
	var observation IdentityReadinessObservation
	err = target.WithinTransaction(ctx, func(tx database.Transaction) error {
		if _, err := tx.Exec(ctx, `SET TRANSACTION ISOLATION LEVEL REPEATABLE READ, READ ONLY`); err != nil {
			return ErrUnavailable
		}
		if err := checkTargetPermission(ctx, tx, c.Config, identity.PermissionImportLegacyPrincipals); err != nil {
			return err
		}
		progress, err := migration.NewImportJournal(tx).Inspect(ctx, migration.ImportIntent{RunID: c.RunID, Scope: IdentityScope, Digest: c.intentDigest(), SourceRows: int64(len(principals)), BatchSize: c.BatchSize})
		if err != nil {
			return journalError(err)
		}
		if !progress.Completed || progress.Processed != int64(len(principals)) || progress.Inserted+progress.Replayed != progress.Processed {
			return ErrConflict
		}
		if err := tx.QueryRow(ctx, `SELECT transaction_timestamp()`).Scan(&observation.ObservedAt); err != nil {
			return ErrUnavailable
		}
		for _, p := range principals {
			exists, err := identity.CheckLegacyPrincipal(ctx, tx, p.model)
			if err != nil {
				return identityImportError(err)
			}
			if !exists {
				return ErrConflict
			}
			if err := checkIdentityMappings(ctx, tx, c, p, true, false); err != nil {
				return err
			}
			state, err := identity.InspectPasswordReadiness(ctx, tx, p.model.User.ID)
			if err != nil {
				return ErrUnavailable
			}
			switch state {
			case identity.PasswordReadinessSuspended:
				observation.Suspended++
			case identity.PasswordReadinessDeactivated:
				observation.Deactivated++
			case identity.PasswordReadinessVerificationRequired:
				observation.VerificationRequired++
			case identity.PasswordReadinessSetupRequired:
				observation.PasswordSetupRequired++
			case identity.PasswordReadinessChangeRequired:
				observation.PasswordChangeRequired++
			case identity.PasswordReadinessCredentialPresent:
				observation.CredentialPresent++
			case identity.PasswordReadinessManualReview:
				observation.ManualReviewRequired++
			default:
				return ErrConflict
			}
			observation.Principals++
		}
		var users, credentials int64
		if err := tx.QueryRow(ctx, `SELECT count(*) FILTER(WHERE target_entity_type='auth.users'),count(*) FILTER(WHERE target_entity_type='auth.credentials') FROM shared.legacy_id_mappings WHERE source_system='kybern_v1' AND source_entity_type IN ('users','students')`).Scan(&users, &credentials); err != nil {
			return ErrUnavailable
		}
		if users != c.SourceRows || credentials != preview.BcryptSelected {
			return ErrConflict
		}
		return checkTargetPermission(ctx, tx, c.Config, identity.PermissionImportLegacyPrincipals)
	})
	if err != nil {
		return report, safeError(ctx, err)
	}
	observation.ObservedAt = observation.ObservedAt.UTC()
	report.Status = "audit_completed"
	report.Observation = &observation
	return report, nil
}
