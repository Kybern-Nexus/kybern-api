package v1import

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
)

type PendingApplicationDecision struct {
	SourceTable    string `json:"source_table"`
	SourceID       string `json:"source_id"`
	Disposition    string `json:"disposition"` // import or hold; never paid/approve
	HoldReason     string `json:"hold_reason,omitempty"`
	SourceCohortID string `json:"source_cohort_id,omitempty"`
	CohortID       string `json:"cohort_id,omitempty"`
	CourseID       string `json:"course_id,omitempty"`
	UserID         string `json:"user_id,omitempty"`
	FirstName      string `json:"first_name,omitempty"` // explicit waitlist name split
	LastName       string `json:"last_name,omitempty"`
}

type PendingApplicationReview struct {
	Config
	TargetSchemaVersion int                          `json:"target_schema_version"`
	ReviewedAt          time.Time                    `json:"reviewed_at"`
	Decisions           []PendingApplicationDecision `json:"decisions"`
}

type VerifiedPendingApplications struct {
	config   PendingApplicationReview
	digest   [32]byte
	verified bool
}

func (PendingApplicationReview) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED PENDING APPLICATION REVIEW]")
}
func (VerifiedPendingApplications) Format(s fmt.State, _ rune) {
	_, _ = io.WriteString(s, "[REDACTED VERIFIED PENDING APPLICATIONS]")
}

func VerifyPendingApplications(raw, sig []byte, key ed25519.PublicKey, now time.Time) (VerifiedPendingApplications, error) {
	if len(raw) == 0 || len(raw) > MaxIdentityReviewBytes || len(key) != ed25519.PublicKeySize || len(sig) != ed25519.SignatureSize || !ed25519.Verify(key, raw, sig) || !uniqueFields(raw) {
		return VerifiedPendingApplications{}, ErrConfig
	}
	v := VerifiedPendingApplications{digest: sha256.Sum256(raw), verified: true}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&v.config) != nil || d.Decode(new(any)) != io.EOF || v.validate(now) != nil {
		return VerifiedPendingApplications{}, ErrConfig
	}
	return v, nil
}

func (v VerifiedPendingApplications) validate(now time.Time) error {
	c := v.config
	b := c.Config
	b.Scope = Scope
	if !v.verified || b.validate(now) != nil || c.TargetSchemaVersion != AcademyApplyTargetVersion || c.Scope != PendingApplicationScope || c.Version != 1 || c.BatchSize != 0 || !projectionDate(c.CutoverAt) || c.CutoverAt.After(now) || c.ReviewedAt.Before(c.CutoverAt) || c.ReviewedAt.After(now) || !c.ReviewedAt.Before(c.ExpiresAt) || c.SourceRows < 1 || c.SourceRows > 1000 || int64(len(c.Decisions)) != c.SourceRows {
		return ErrConfig
	}
	seen := map[string]bool{}
	owners := map[string]bool{}
	for _, d := range c.Decisions {
		k := d.SourceTable + ":" + d.SourceID
		if (d.SourceTable != "waitlist" && d.SourceTable != "cohort_applications") || seen[k] || (migration.LegacyIDKey{SourceSystem: "kybern_v1", SourceEntity: d.SourceTable, SourceID: d.SourceID, TargetEntity: "academy.applications"}).Validate() != nil {
			return ErrConfig
		}
		seen[k] = true
		if d.Disposition == "hold" {
			if d.HoldReason != "identity_unresolved" && d.HoldReason != "paid_or_ambiguous" && d.HoldReason != "duplicate" && d.HoldReason != "invalid_profile" && d.HoldReason != "routing_unresolved" {
				return ErrConfig
			}
			if d.SourceCohortID != "" || d.CohortID != "" || d.CourseID != "" || d.UserID != "" || d.FirstName != "" || d.LastName != "" {
				return ErrConfig
			}
			continue
		}
		if d.Disposition != "import" || d.HoldReason != "" || d.SourceCohortID == "" || !canonicalUUID(d.CohortID) || !canonicalUUID(d.CourseID) || !canonicalUUID(d.UserID) || owners[d.UserID+":"+d.CourseID] || d.SourceTable == "cohort_applications" && (d.FirstName != "" || d.LastName != "") {
			return ErrConfig
		}
		owners[d.UserID+":"+d.CourseID] = true
	}
	return nil
}

type PendingApplicationReport struct {
	Status                string `json:"status"`
	Imported              int64  `json:"imported"`
	Replayed              int64  `json:"replayed"`
	Drafts                int64  `json:"drafts"`
	Expired               int64  `json:"expired"`
	Held                  int64  `json:"held"`
	TargetWritten         bool   `json:"target_written"`
	NotificationsSent     bool   `json:"notifications_sent"`
	FullMigrationComplete bool   `json:"full_migration_complete"`
}

// RunPendingApplications is atomic and rehearsal-only. An explicit imported
// Identity mapping is mandatory. Missing accounts/ambiguous duplicates remain
// holds; this path neither creates accounts nor assumes address control.
func RunPendingApplications(ctx context.Context, v VerifiedPendingApplications, sourceURL, targetURL string, apply bool) (PendingApplicationReport, error) {
	blocked := PendingApplicationReport{Status: "blocked"}
	if v.validate(time.Now()) != nil {
		return blocked, ErrConfig
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	c := v.config
	conn, stx, name, err := openSource(ctx, sourceURL)
	if err != nil {
		return blocked, err
	}
	defer conn.Close(context.Background())
	defer stx.Rollback(context.Background())
	s, snapshot, err := readPendingSource(ctx, stx, name)
	if err != nil {
		return blocked, err
	}
	if name != c.SourceDatabase || !snapshot.matchesPin(c) || snapshot.Rows != c.SourceRows || snapshot.SHA256 != c.SourceSHA256 {
		return blocked, ErrSource
	}
	graphs := map[string]academy.LegacyApplicationGraph{}
	emails := map[string]string{}
	report := PendingApplicationReport{Status: "validated"}
	for _, d := range c.Decisions {
		k := d.SourceTable + ":" + d.SourceID
		if _, ok := s.rows[k]; !ok {
			return blocked, ErrSource
		}
		if d.Disposition == "hold" {
			report.Held++
			continue
		}
		g, email, e := pendingGraph(c, d, s)
		if e != nil {
			return blocked, e
		}
		graphs[k] = g
		emails[k] = email
		if g.Application.Status == academy.ApplicationStatusDraft {
			report.Drafts++
		} else {
			report.Expired++
		}
	}
	target, err := database.Open(ctx, targetURL)
	if err != nil {
		return blocked, ErrUnavailable
	}
	defer target.Close()
	err = target.WithinTransaction(ctx, func(tx database.Transaction) error {
		if !apply {
			if _, e := tx.Exec(ctx, `SET TRANSACTION READ ONLY`); e != nil {
				return ErrUnavailable
			}
		}
		if _, e := tx.Exec(ctx, `SET LOCAL lock_timeout='5s'; SET LOCAL statement_timeout='30s'`); e != nil {
			return ErrUnavailable
		}
		if apply {
			var locked bool
			if tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(730003,13)`).Scan(&locked) != nil {
				return ErrUnavailable
			}
			if !locked {
				return ErrBusy
			}
			if identity.LockMigrationAuthorization(ctx, tx) != nil {
				return ErrUnavailable
			}
			if _, e := tx.Exec(ctx, `LOCK TABLE academy.cohorts,academy.courses,academy.applications,academy.application_profiles,academy.enrollments,academy.seat_reservations,shared.legacy_id_mappings IN SHARE ROW EXCLUSIVE MODE`); e != nil {
				return ErrUnavailable
			}
		}
		if e := checkTargetPermission(ctx, tx, c.Config, PermissionApplyPendingApplications); e != nil {
			return e
		}
		registry := migration.NewLegacyIDRepository(tx)
		journal := migration.NewImportJournal(tx)
		progress := migration.ImportProgress{}
		if apply {
			var e error
			progress, e = journal.Start(ctx, migration.ImportIntent{RunID: c.RunID, Scope: PendingApplicationScope, Digest: v.digest, SourceRows: c.SourceRows, BatchSize: len(c.Decisions)})
			if e != nil {
				return journalError(e)
			}
			if progress.Processed != 0 && !progress.Completed {
				return ErrConflict
			}
		}
		for _, d := range c.Decisions {
			if d.Disposition == "hold" {
				continue
			}
			k := d.SourceTable + ":" + d.SourceID
			g := graphs[k]
			var routeRun string
			for _, r := range []struct{ entity, id string }{{"academy.cohorts", d.CohortID}, {"academy.courses", d.CourseID}} {
				m, e := registry.Lookup(ctx, migration.LegacyIDKey{SourceSystem: "kybern_v1", SourceEntity: "cohorts", SourceID: d.SourceCohortID, TargetEntity: r.entity})
				if e != nil || m.TargetID != r.id || routeRun != "" && routeRun != m.CreatedByRunID {
					return ErrConflict
				}
				routeRun = m.CreatedByRunID
			}
			var catalogueComplete bool
			if tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM shared.import_runs r JOIN shared.import_completions c ON c.run_id=r.id WHERE r.id=$1::uuid AND r.scope='academy_catalogue')`, routeRun).Scan(&catalogueComplete) != nil || !catalogueComplete {
				return ErrConflict
			}
			imported, _, e := identity.InspectLegacySubject(ctx, tx, identity.UserID(d.UserID))
			if e != nil || !imported {
				return ErrConflict
			}
			var validRoute bool
			if tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM academy.courses WHERE id=$1::uuid AND cohort_id=$2::uuid)`, d.CourseID, d.CohortID).Scan(&validRoute) != nil || !validRoute {
				return ErrConflict
			}
			if !progress.Completed {
				var email, status string
				if tx.QueryRow(ctx, `SELECT normalized_email,status FROM auth.users WHERE id=$1::uuid`, d.UserID).Scan(&email, &status) != nil || email != emails[k] || (status != "active" && status != "pending") {
					return ErrConflict
				}
			}
			refs := s.accounts[emails[k]]
			if len(refs) == 0 {
				// Application-only subjects require explicit alias provenance from
				// the separate, completed Identity stage; no email-only adoption.
				m, e := registry.Lookup(ctx, migration.LegacyIDKey{SourceSystem: "kybern_v1", SourceEntity: d.SourceTable, SourceID: d.SourceID, TargetEntity: "auth.users"})
				if e != nil || m.TargetID != d.UserID {
					return ErrConflict
				}
				var complete bool
				if tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM shared.import_runs r JOIN shared.import_completions c ON c.run_id=r.id WHERE r.id=$1::uuid AND r.scope=$2)`, m.CreatedByRunID, ApplicantIdentityScope).Scan(&complete) != nil || !complete {
					return ErrConflict
				}
			}
			for _, ref := range refs {
				m, e := registry.Lookup(ctx, migration.LegacyIDKey{SourceSystem: "kybern_v1", SourceEntity: ref.Table, SourceID: ref.ID, TargetEntity: "auth.users"})
				if e != nil || m.TargetID != d.UserID {
					return ErrConflict
				}
			}
			if !apply {
				var exists bool
				if tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM academy.applications WHERE id=$1::uuid OR (applicant_user_id=$2::uuid AND course_id=$3::uuid))`, g.Application.ID, d.UserID, d.CourseID).Scan(&exists) != nil {
					return ErrUnavailable
				}
				if exists {
					return ErrConflict
				}
				continue
			}
			for _, r := range []struct{ entity, id string }{{"academy.applications", string(g.Application.ID)}, {"academy.application_profiles", string(g.Profile.ID)}} {
				m := migration.LegacyIDMappingRequest{Key: migration.LegacyIDKey{SourceSystem: "kybern_v1", SourceEntity: d.SourceTable, SourceID: d.SourceID, TargetEntity: r.entity}, TargetID: r.id, Method: migration.LegacyIDMappingSynthetic, CreatedByRunID: c.RunID}
				if progress.Completed {
					stored, e := registry.Lookup(ctx, m.Key)
					if e != nil || stored.LegacyIDMappingRequest != m {
						return ErrConflict
					}
				} else {
					stored, e := registry.Resolve(ctx, m)
					if e != nil || stored.Replayed {
						return ErrConflict
					}
				}
			}
			if progress.Completed {
				ok, e := academy.InspectLegacyApplication(ctx, tx, g)
				if e != nil || !ok {
					return ErrConflict
				}
				report.Replayed++
			} else {
				if e := academy.ImportLegacyApplication(ctx, tx, g); e != nil {
					return ErrConflict
				}
				report.Imported++
			}
		}
		if apply && !progress.Completed {
			if _, e := journal.Advance(ctx, c.RunID, progress, report.Imported, report.Held); e != nil {
				return journalError(e)
			}
			if e := journal.Complete(ctx, c.RunID); e != nil {
				return journalError(e)
			}
			report.TargetWritten = true
		}
		return checkTargetPermission(ctx, tx, c.Config, PermissionApplyPendingApplications)
	})
	if err != nil {
		return blocked, safeError(ctx, err)
	}
	if apply {
		report.Status = "pending_applications_imported"
		if !report.TargetWritten {
			report.Status = "pending_applications_replayed"
		}
	}
	return report, nil
}
