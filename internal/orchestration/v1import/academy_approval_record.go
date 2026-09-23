package v1import

import (
	"context"
	"errors"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
)

func RecordAcademyApproval(ctx context.Context, v VerifiedAcademyCurriculumReview, sourceURL, targetURL string) (AcademyCurriculumReviewReport, error) {
	blocked := AcademyCurriculumReviewReport{Status: "blocked", ApprovalKind: "migration_time"}
	if !v.verified || v.config.Version != 2 {
		return blocked, ErrConfig
	}
	r, err := ValidateAcademyCurriculumReview(ctx, v, sourceURL, targetURL)
	if err != nil {
		return r, err
	}
	blocked.RunID = r.RunID
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	db, err := database.Open(ctx, targetURL)
	if err != nil {
		return blocked, ErrUnavailable
	}
	defer db.Close()
	inserted := false
	err = db.WithinTransaction(ctx, func(tx database.Transaction) error {
		if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout='3s'; SET LOCAL statement_timeout='10s'`); err != nil {
			return ErrUnavailable
		}
		if err := identity.LockMigrationAuthorization(ctx, tx); err != nil {
			return ErrUnavailable
		}
		c := v.config
		for _, p := range []string{identity.PermissionImportLegacyPrincipals, academy.PermissionCohortAdminister, academy.PermissionCourseAdminister, academy.PermissionCurriculumReview, academy.PermissionRecordMigrationApproval} {
			if err := checkTargetPermission(ctx, tx, c.Catalogue.Config, p); err != nil {
				return err
			}
		}
		authorizer, err := identity.NewPostgreSQLAuthorizationService(tx)
		if err != nil {
			return ErrUnavailable
		}
		for _, cohort := range c.Catalogue.Cohorts {
			for _, id := range []string{cohort.Course.LeadInstructorID, cohort.Course.CurriculumAuthorID} {
				imported, active, err := identity.InspectLegacySubject(ctx, tx, identity.UserID(id))
				if err != nil {
					return ErrUnavailable
				}
				if !imported || !active {
					return ErrConflict
				}
				allowed, err := authorizer.HasPermission(ctx, identity.UserID(id), academy.PermissionCurriculumManage)
				if err != nil {
					return ErrUnavailable
				}
				if !allowed {
					return ErrConflict
				}
			}
		}
		if c.validate(time.Now()) != nil {
			return ErrConfig
		}
		inserted, err = academy.RecordMigrationApproval(ctx, tx, c.Catalogue.RunID, academy.UserID(c.Catalogue.ActorID), c.ApprovedAt, v.raw, v.signature, v.key)
		if errors.Is(err, academy.ErrAdministrationConflict) {
			return ErrConflict
		}
		if err != nil {
			return ErrUnavailable
		}
		return nil
	})
	if err != nil {
		return blocked, safeError(ctx, err)
	}
	r.Status = "approval_recorded"
	if !inserted {
		r.Status = "approval_replayed"
	}
	r.ApprovalRecordWritten = inserted
	r.TargetWritten = inserted
	r.ApprovalRecordReplayed = !inserted
	return r, nil
}
