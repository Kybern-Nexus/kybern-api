package v1import

import (
	"context"
	"encoding/hex"
	"errors"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
	"github.com/google/uuid"
)

const AssignmentHistoryImportScope = "academy_assignment_history_import"

type AssignmentHistoryImportReport struct {
	Status                             string `json:"status"`
	Definitions                        int    `json:"definitions"`
	Submissions                        int    `json:"submissions"`
	TerminalResults                    int64  `json:"terminal_results"`
	LateSubmissions                    int64  `json:"late_submissions"`
	UnverifiedFileRows                 int64  `json:"unverified_file_rows"`
	Imported                           int    `json:"imported"`
	Replayed                           int    `json:"replayed"`
	Compared                           int    `json:"compared"`
	TargetWritten                      bool   `json:"target_written"`
	HistoricalTargetMatches            bool   `json:"historical_target_matches"`
	FilesVerified                      bool   `json:"files_verified"`
	HistoricalAttributionReconstructed bool   `json:"historical_attribution_reconstructed"`
	FullMigrationComplete              bool   `json:"full_migration_complete"`
}

// V1 review signatures remain validation-only. Explicit v2 assent persists
// immutable evidence, never operational assignments or newly manufactured grades.
func RunAssignmentHistoryImport(ctx context.Context, v VerifiedAcademyAssignmentHistory, sourceURL, targetURL, mode string) (AssignmentHistoryImportReport, error) {
	blocked := AssignmentHistoryImportReport{Status: "blocked"}
	c := v.config
	total := len(c.Definitions) + len(c.Submissions)
	if !v.verified || c.validate(time.Now()) != nil || total > 1000 || (mode != "validate" && mode != "apply" && mode != "reconcile") || mode != "validate" && c.Version != 2 {
		return blocked, ErrConfig
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	weeks := map[string]assignmentSourceWeek{}
	submissions := map[string]assignmentSourceSubmission{}
	s, err := inspectAcademyAssignmentRows(ctx, sourceURL, c.CutoverAt, func(w assignmentSourceWeek) { weeks[*w.ID] = w }, func(a assignmentSourceSubmission) { submissions[stringValue(a.ID)] = a })
	if err != nil {
		return blocked, err
	}
	if !s.Snapshot.matchesPin(c) || s.Snapshot.Database != c.SourceDatabase || s.Snapshot.Rows != c.SourceRows || s.Snapshot.SHA256 != c.SourceSHA256 || len(s.Reasons) != 0 || s.MissingInstructions != 0 || s.MissingDueDates != 0 || s.DueDatesWithoutDefinition != 0 || s.SubmissionTimestampFallbacks != 0 {
		return blocked, ErrSource
	}
	rows := make([]assignmentSourceSubmission, 0, len(submissions))
	for _, a := range submissions {
		rows = append(rows, a)
	}
	late, err := validateAssignmentHistoryRows(c, weeks, rows)
	if err != nil {
		return blocked, err
	}
	r := AssignmentHistoryImportReport{Status: "validated", Definitions: len(c.Definitions), Submissions: len(c.Submissions), TerminalResults: s.GradeReviewRows, LateSubmissions: late, UnverifiedFileRows: s.FileManifestReviewRows}
	db, err := database.Open(ctx, targetURL)
	if err != nil {
		return blocked, ErrUnavailable
	}
	defer db.Close()
	sourceDigest, _ := hex.DecodeString(c.SourceSHA256)
	p := academy.LegacyAssignmentProvenance{RunID: c.RunID, ActorID: academy.UserID(c.ActorID), CutoverAt: c.CutoverAt, ReviewedAt: c.ReviewedAt, ReviewDigest: v.digest}
	copy(p.SourceDigest[:], sourceDigest)
	err = db.WithinTransaction(ctx, func(tx database.Transaction) error {
		if mode != "apply" {
			if _, err := tx.Exec(ctx, `SET TRANSACTION ISOLATION LEVEL REPEATABLE READ READ ONLY`); err != nil {
				return ErrUnavailable
			}
		}
		if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout='3s'; SET LOCAL statement_timeout='20s'`); err != nil {
			return ErrUnavailable
		}
		if mode == "apply" {
			var locked bool
			if tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(730003,18)`).Scan(&locked) != nil {
				return ErrUnavailable
			}
			if !locked {
				return ErrBusy
			}
			if identity.LockMigrationAuthorization(ctx, tx) != nil {
				return ErrUnavailable
			}
			if _, err := tx.Exec(ctx, `LOCK TABLE academy.cohorts,academy.courses,academy.curriculum_versions,academy.curriculum_weeks,academy.enrollments,academy.legacy_assignment_definitions,academy.legacy_assignment_results,shared.legacy_id_mappings IN SHARE ROW EXCLUSIVE MODE`); err != nil {
				return ErrUnavailable
			}
		}
		check := func() error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if c.validate(time.Now()) != nil {
				return ErrConfig
			}
			for _, permission := range []string{identity.PermissionImportLegacyPrincipals, PermissionApplyLearningHistory, academy.PermissionCohortAdminister, academy.PermissionAssignmentManage, academy.PermissionRecordMigrationApproval} {
				if err := checkTargetPermission(ctx, tx, c.Config, permission); err != nil {
					return err
				}
			}
			return nil
		}
		if err := check(); err != nil {
			return err
		}
		registry := migration.NewLegacyIDRepository(tx)
		defs := map[string]academy.LegacyAssignmentDefinition{}
		var results []academy.LegacyAssignmentResult
		var mappings []migration.LegacyIDMappingRequest
		add := func(table, source, target, id string) {
			mappings = append(mappings, migration.LegacyIDMappingRequest{Key: migration.LegacyIDKey{SourceSystem: "kybern_v1", SourceEntity: table, SourceID: source, TargetEntity: target}, TargetID: id, Method: migration.LegacyIDMappingSynthetic, CreatedByRunID: c.RunID})
		}
		for _, decision := range c.Definitions {
			w := weeks[decision.SourceID]
			week, err := learningPrerequisite(ctx, tx, registry, "cohort_weeks", decision.SourceID, "academy.curriculum_weeks", "academy_catalogue")
			if err != nil {
				return err
			}
			course, version, _, _, err := academy.LegacySessionRoute(ctx, tx, academy.CurriculumWeekID(week))
			if err != nil {
				return ErrTarget
			}
			mapped, err := learningPrerequisite(ctx, tx, registry, "cohorts", stringValue(w.CohortID), "academy.courses", "academy_catalogue")
			if err != nil || mapped != string(course) {
				return ErrTarget
			}
			d := academy.LegacyAssignmentDefinition{ID: assignmentHistoryID(c.Config, "cohort_weeks", decision.SourceID), CourseID: course, VersionID: version, WeekID: academy.CurriculumWeekID(week), EvidenceRef: decision.EvidenceRef, Source: w}
			if d.Validate(p) != nil {
				return ErrSource
			}
			defs[decision.SourceID] = d
			add("cohort_weeks", decision.SourceID, "academy.legacy_assignment_definitions", d.ID)
		}
		for _, decision := range c.Submissions {
			s := submissions[decision.SourceID]
			d, ok := defs[stringValue(s.WeekID)]
			if !ok {
				return ErrSource
			}
			user, err := learningPrerequisite(ctx, tx, registry, "students", stringValue(s.StudentID), "auth.users", IdentityScope)
			if err != nil {
				return err
			}
			imported, _, err := identity.InspectLegacySubject(ctx, tx, identity.UserID(user))
			if err != nil || !imported {
				return ErrTarget
			}
			enrollment, err := learningPrerequisite(ctx, tx, registry, "students", stringValue(s.StudentID), "academy.enrollments", "academy_enrollment_apply")
			if err != nil {
				return err
			}
			e, _, _, receipt, err := academy.LegacyCapstoneContext(ctx, tx, academy.EnrollmentID(enrollment))
			if err != nil || !receipt || string(e.UserID) != user || e.CourseID != d.CourseID {
				return ErrTarget
			}
			at := s.CreatedAt
			if at == nil || e.ActivatedAt == nil || at.Before(*e.ActivatedAt) || e.CompletedAt != nil && at.After(*e.CompletedAt) || e.DisqualifiedAt != nil && !at.Before(*e.DisqualifiedAt) || e.CancelledAt != nil && !at.Before(*e.CancelledAt) {
				return ErrSource
			}
			result := academy.LegacyAssignmentResult{ID: assignmentHistoryID(c.Config, "assignments", decision.SourceID), DefinitionID: d.ID, EnrollmentID: e.ID, CourseID: e.CourseID, UserID: e.UserID, EvidenceRef: decision.EvidenceRef, Source: s}
			if result.Validate(p) != nil {
				return ErrSource
			}
			results = append(results, result)
			add("assignments", decision.SourceID, "academy.legacy_assignment_results", result.ID)
		}
		journal := migration.NewImportJournal(tx)
		intent := migration.ImportIntent{RunID: c.RunID, Scope: AssignmentHistoryImportScope, Digest: v.digest, SourceRows: int64(total), BatchSize: total}
		progress := migration.ImportProgress{}
		if mode == "apply" {
			progress, err = journal.Start(ctx, intent)
		} else if mode == "reconcile" {
			progress, err = journal.Inspect(ctx, intent)
		}
		if err != nil {
			return journalError(err)
		}
		if progress.Processed != 0 && !progress.Completed || mode == "reconcile" && !progress.Completed || progress.Completed && progress.Processed != int64(total) {
			return ErrConflict
		}
		for _, m := range mappings {
			stored, err := registry.Lookup(ctx, m.Key)
			if progress.Completed {
				if err != nil || stored.LegacyIDMappingRequest != m {
					return ErrConflict
				}
			} else if err == nil {
				return ErrConflict
			} else if !errors.Is(err, migration.ErrLegacyIDMappingNotFound) {
				return ErrUnavailable
			}
		}
		for _, decision := range c.Definitions {
			d := defs[decision.SourceID]
			if progress.Completed {
				ok, err := academy.InspectLegacyAssignmentDefinition(ctx, tx, d, p)
				if err != nil || !ok {
					return ErrConflict
				}
				r.Compared++
				continue
			}
			var present bool
			if tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM academy.legacy_assignment_definitions WHERE id=$1::uuid OR source_id=$2 OR curriculum_week_id=$3::uuid)`, d.ID, *d.Source.ID, d.WeekID).Scan(&present) != nil {
				return ErrUnavailable
			}
			if present {
				return ErrConflict
			}
			if mode == "apply" {
				if err := academy.ImportLegacyAssignmentDefinition(ctx, tx, d, p); err != nil {
					return ErrConflict
				}
			}
		}
		for _, result := range results {
			if progress.Completed {
				ok, err := academy.InspectLegacyAssignmentResult(ctx, tx, result, p)
				if err != nil || !ok {
					return ErrConflict
				}
				r.Compared++
				continue
			}
			var present bool
			if tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM academy.legacy_assignment_results WHERE id=$1::uuid OR source_id=$2::uuid OR (definition_id=$3::uuid AND enrollment_id=$4::uuid))`, result.ID, *result.Source.ID, result.DefinitionID, result.EnrollmentID).Scan(&present) != nil {
				return ErrUnavailable
			}
			if present {
				return ErrConflict
			}
			if mode == "apply" {
				if err := academy.ImportLegacyAssignmentResult(ctx, tx, result, p); err != nil {
					return ErrConflict
				}
			}
		}
		if mode == "apply" && !progress.Completed {
			for _, m := range mappings {
				if _, err := registry.Resolve(ctx, m); err != nil {
					return ErrConflict
				}
			}
		}
		var count int
		if tx.QueryRow(ctx, `SELECT count(*) FROM shared.legacy_id_mappings WHERE created_by_run_id=$1::uuid`, c.RunID).Scan(&count) != nil {
			return ErrUnavailable
		}
		if mode == "validate" && count != 0 || mode != "validate" && count != len(mappings) {
			return ErrConflict
		}
		if mode == "apply" && !progress.Completed {
			if _, err := journal.Advance(ctx, c.RunID, progress, int64(total), 0); err != nil {
				return journalError(err)
			}
			if err := journal.Complete(ctx, c.RunID); err != nil {
				return journalError(err)
			}
			r.Status = "assignment_history_imported"
			r.Imported = total
			r.TargetWritten = true
		} else if progress.Completed {
			r.Status = "assignment_history_matches"
			r.Replayed = total
			r.HistoricalTargetMatches = true
		}
		return check()
	})
	if err != nil {
		return blocked, safeError(ctx, err)
	}
	return r, nil
}
func assignmentHistoryID(c Config, table, source string) string {
	return uuid.NewSHA1(uuid.MustParse(c.Namespace), []byte("kybern-v1/assignment-history/v1\x00"+table+"\x00"+source)).String()
}
