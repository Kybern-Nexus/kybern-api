package v1import

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
	"github.com/google/uuid"
)

type CapstoneHistoryReport struct {
	Status                   string `json:"status"`
	SourceCapstones          int    `json:"source_capstones"`
	SourceAlumni             int    `json:"source_alumni"`
	HeldCapstones            int    `json:"held_capstones"`
	HeldAlumni               int    `json:"held_alumni"`
	Imported                 int    `json:"imported"`
	Replayed                 int    `json:"replayed"`
	Compared                 int    `json:"compared"`
	PublishedSnapshots       int    `json:"published_snapshots"`
	OptionalURLsCleared      int    `json:"optional_urls_cleared"`
	CohortNamesCanonicalized int    `json:"cohort_names_canonicalized"`
	TimestampFallbacks       int    `json:"timestamp_fallbacks"`
	TargetWritten            bool   `json:"target_written"`
	HistoricalTargetMatches  bool   `json:"historical_target_matches"`
	FullMigrationComplete    bool   `json:"full_migration_complete"`
}

// RunCapstoneHistory supports validate, apply and reconcile. Only signed v2
// permits apply/reconcile; a v1 review is never silently upgraded to writes.
func RunCapstoneHistory(ctx context.Context, v VerifiedCapstoneHistory, sourceURL, targetURL, mode string) (CapstoneHistoryReport, error) {
	blocked := CapstoneHistoryReport{Status: "blocked"}
	if v.validate(time.Now()) != nil || (mode != "validate" && mode != "apply" && mode != "reconcile") || mode != "validate" && v.config.Version != 2 {
		return blocked, ErrConfig
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	c := v.config
	conn, sourceTx, name, err := openSource(ctx, sourceURL)
	if err != nil {
		return blocked, err
	}
	defer conn.Close(context.Background())
	defer sourceTx.Rollback(context.Background())
	s, err := readCapstoneSource(ctx, sourceTx, name)
	if err != nil {
		return blocked, err
	}
	if !s.Snapshot.matchesPin(c) || s.Snapshot.Database != c.SourceDatabase || s.Snapshot.Rows != c.SourceRows || s.Snapshot.SHA256 != c.SourceSHA256 || len(c.Capstones) != len(s.Projects) || len(c.Alumni) != len(s.Alumni) {
		return blocked, ErrSource
	}
	projects := map[string]CapstoneDecision{}
	publications := map[string]CapstoneAlumniDecision{}
	r := CapstoneHistoryReport{Status: "validated", SourceCapstones: len(s.Projects), SourceAlumni: len(s.Alumni)}
	for _, d := range c.Capstones {
		if _, ok := s.Projects[d.SourceID]; !ok {
			return blocked, ErrSource
		}
		if d.Disposition == "hold" {
			r.HeldCapstones++
		} else {
			projects[d.SourceID] = d
		}
	}
	for _, d := range c.Alumni {
		if _, ok := s.Alumni[d.SourceID]; !ok {
			return blocked, ErrSource
		}
		if d.Disposition == "hold" {
			r.HeldAlumni++
		} else {
			publications[d.CapstoneSourceID] = d
		}
	}
	// An all-held review is useful validation evidence, not an import run.
	// Avoid writing a journal while reporting zero destination writes.
	if mode != "validate" && len(projects) == 0 {
		return blocked, ErrConfig
	}
	db, err := database.Open(ctx, targetURL)
	if err != nil {
		return blocked, ErrUnavailable
	}
	defer db.Close()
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
			if tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(730003,16)`).Scan(&locked) != nil {
				return ErrUnavailable
			}
			if !locked {
				return ErrBusy
			}
			if identity.LockMigrationAuthorization(ctx, tx) != nil {
				return ErrUnavailable
			}
			if _, err := tx.Exec(ctx, `LOCK TABLE academy.cohorts,academy.courses,academy.enrollments,academy.capstones,academy.capstone_revisions,academy.capstone_reviews,academy.graduations,academy.alumni_profiles,shared.legacy_id_mappings IN SHARE ROW EXCLUSIVE MODE`); err != nil {
				return ErrUnavailable
			}
		}
		check := func() error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if v.validate(time.Now()) != nil {
				return ErrConfig
			}
			for _, p := range []string{identity.PermissionImportLegacyPrincipals, PermissionApplyAcademyImport, academy.PermissionGraduationManage} {
				if err := checkTargetPermission(ctx, tx, c.Config, p); err != nil {
					return err
				}
			}
			return nil
		}
		if err := check(); err != nil {
			return err
		}
		registry := migration.NewLegacyIDRepository(tx)
		journal := migration.NewImportJournal(tx)
		intent := migration.ImportIntent{RunID: c.RunID, Scope: CapstoneHistoryScope, Digest: v.digest, SourceRows: int64(len(projects)), BatchSize: max(1, len(projects))}
		progress := migration.ImportProgress{}
		if mode == "apply" {
			progress, err = journal.Start(ctx, intent)
		} else if mode == "reconcile" {
			progress, err = journal.Inspect(ctx, intent)
		}
		if err != nil {
			return journalError(err)
		}
		if progress.Processed != 0 && !progress.Completed || mode == "reconcile" && !progress.Completed || progress.Completed && progress.Processed != int64(len(projects)) {
			return ErrConflict
		}
		expectedMappings := 0
		for _, d := range c.Capstones {
			if d.Disposition == "hold" {
				continue
			}
			row := s.Projects[d.SourceID]
			student, ok := s.Students[stringValue(row.StudentID)]
			if !ok {
				return ErrSource
			}
			e, cohortName, courseName, receipt, err := academy.LegacyCapstoneContext(ctx, tx, academy.EnrollmentID(d.EnrollmentID))
			if err != nil || !receipt {
				return ErrTarget
			}
			if err := checkCapstonePrerequisites(ctx, tx, registry, d, row, student, e); err != nil {
				return err
			}
			if !progress.Completed && (e.Status != academy.EnrollmentStatusActive || e.PaymentLockID != nil || !e.UpdatedAt.Equal(d.ExpectedEnrollmentUpdatedAt)) {
				return ErrConflict
			}
			g, counts, err := capstoneGraph(c, d, row, student, publications[d.SourceID], s.Alumni, e, cohortName, courseName)
			if err != nil {
				return err
			}
			r.OptionalURLsCleared += counts.OptionalURLsCleared
			r.CohortNamesCanonicalized += counts.CohortNamesCanonicalized
			r.TimestampFallbacks += counts.TimestampFallbacks
			if g.Alumni != nil {
				r.PublishedSnapshots++
			}
			mappings := capstoneMappings(c, d, publications[d.SourceID], g)
			expectedMappings += len(mappings)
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
			if progress.Completed {
				matches, err := academy.InspectLegacyCapstoneHistory(ctx, tx, g)
				if err != nil || !matches {
					return ErrConflict
				}
				r.Compared++
				continue
			}
			absent, err := academy.LegacyCapstoneDestinationAbsent(ctx, tx, g)
			if err != nil || !absent {
				return ErrConflict
			}
			if mode == "apply" {
				if err := academy.ImportLegacyCapstone(ctx, tx, g, capstoneReviewerLookup{tx}); err != nil {
					return ErrConflict
				}
				for _, m := range mappings {
					if _, err := registry.Resolve(ctx, m); err != nil {
						return ErrConflict
					}
				}
				matches, err := academy.InspectLegacyCapstoneHistory(ctx, tx, g)
				if err != nil || !matches {
					return ErrConflict
				}
			}
		}
		var actualMappings int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM shared.legacy_id_mappings WHERE created_by_run_id=$1::uuid`, c.RunID).Scan(&actualMappings); err != nil {
			return ErrUnavailable
		}
		if mode == "validate" {
			if actualMappings != 0 {
				return ErrConflict
			}
		} else if actualMappings != expectedMappings {
			return ErrConflict
		}
		if mode == "apply" && !progress.Completed {
			if len(projects) > 0 {
				if _, err := journal.Advance(ctx, c.RunID, progress, int64(len(projects)), 0); err != nil {
					return journalError(err)
				}
			}
			if err := journal.Complete(ctx, c.RunID); err != nil {
				return journalError(err)
			}
			r.Status = "capstone_history_imported"
			r.Imported = len(projects)
			r.TargetWritten = len(projects) > 0
		} else if mode == "apply" {
			r.Status = "capstone_history_replayed"
			r.Replayed = len(projects)
		}
		if mode == "reconcile" {
			r.Status = "capstone_history_matches"
			r.HistoricalTargetMatches = true
		}
		return check()
	})
	if err != nil {
		return blocked, safeError(ctx, err)
	}
	return r, nil
}

func checkCapstonePrerequisites(ctx context.Context, tx database.Transaction, registry *migration.LegacyIDRepository, d CapstoneDecision, row capstoneSourceRow, student capstoneStudentRow, e academy.Enrollment) error {
	look := func(entity, source, target, id, scope string) error {
		m, err := registry.Lookup(ctx, migration.LegacyIDKey{SourceSystem: "kybern_v1", SourceEntity: entity, SourceID: source, TargetEntity: target})
		if err != nil || m.TargetID != id {
			return ErrTarget
		}
		var complete bool
		if tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM shared.import_runs r JOIN shared.import_completions c ON c.run_id=r.id WHERE r.id=$1::uuid AND r.scope=$2)`, m.CreatedByRunID, scope).Scan(&complete) != nil || !complete {
			return ErrTarget
		}
		return nil
	}
	if err := look("students", stringValue(row.StudentID), "auth.users", string(e.UserID), IdentityScope); err != nil {
		return err
	}
	if err := look("students", stringValue(row.StudentID), "academy.enrollments", string(e.ID), "academy_enrollment_apply"); err != nil {
		return err
	}
	for _, r := range []struct{ target, id string }{{"academy.cohorts", string(e.CohortID)}, {"academy.courses", string(e.CourseID)}} {
		if err := look("cohorts", stringValue(student.CohortID), r.target, r.id, "academy_catalogue"); err != nil {
			return err
		}
	}
	imported, _, err := identity.InspectLegacySubject(ctx, tx, identity.UserID(e.UserID))
	if err != nil || !imported {
		return ErrTarget
	}
	if d.ReviewAt != nil {
		if err := look(d.ReviewerSourceTable, d.ReviewerSourceID, "auth.users", d.ReviewerUserID, IdentityScope); err != nil {
			return err
		}
		imported, _, err := identity.InspectLegacySubject(ctx, tx, identity.UserID(d.ReviewerUserID))
		if err != nil || !imported {
			return ErrTarget
		}
	}
	return nil
}

type capstoneReviewerLookup struct{ tx database.Transaction }

func (p capstoneReviewerLookup) LegacyCapstoneReviewerExists(ctx context.Context, id academy.UserID) (bool, error) {
	_, err := identity.NewUserRepository(p.tx).FindByID(ctx, identity.UserID(id))
	if errors.Is(err, identity.ErrUserNotFound) {
		return false, nil
	}
	return err == nil, err
}

func capstoneID(c Config, table, id, target string) string {
	return uuid.NewSHA1(uuid.MustParse(c.Namespace), []byte("kybern-v1/capstone-history/v1\x00"+table+"\x00"+id+"\x00"+target)).String()
}

func capstoneMappings(c CapstoneHistoryReview, d CapstoneDecision, a CapstoneAlumniDecision, g academy.LegacyCapstoneGraph) []migration.LegacyIDMappingRequest {
	var out []migration.LegacyIDMappingRequest
	add := func(table, source, target, id string) {
		out = append(out, migration.LegacyIDMappingRequest{Key: migration.LegacyIDKey{SourceSystem: "kybern_v1", SourceEntity: table, SourceID: source, TargetEntity: target}, TargetID: id, Method: migration.LegacyIDMappingSynthetic, CreatedByRunID: c.RunID})
	}
	add("capstone_projects", d.SourceID, "academy.capstones", string(g.Capstone.ID))
	add("capstone_projects", d.SourceID, "academy.capstone_revisions", string(g.Capstone.Revisions[0].ID))
	for _, r := range g.Capstone.Reviews {
		add("capstone_projects", d.SourceID, "academy.capstone_reviews", string(r.ID))
	}
	if g.Graduation != nil {
		add("capstone_projects", d.SourceID, "academy.graduations", string(g.Graduation.ID))
	}
	if g.Alumni != nil {
		add("alumni_profiles", a.SourceID, "academy.alumni_profiles", string(g.Alumni.ID))
	}
	return out
}

func capstoneOptionalURL(s string, counts *CapstoneHistoryReport) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil || len(s) > 2048 || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" {
		counts.OptionalURLsCleared++
		return ""
	}
	return s
}

func capstoneGraph(c CapstoneHistoryReview, d CapstoneDecision, s capstoneSourceRow, student capstoneStudentRow, p CapstoneAlumniDecision, alumni map[string]capstoneAlumniRow, e academy.Enrollment, cohortName, courseName string) (academy.LegacyCapstoneGraph, CapstoneHistoryReport, error) {
	counts := CapstoneHistoryReport{}
	if s.CreatedAt == nil || !projectionDate(*s.CreatedAt) || s.CreatedAt.After(c.CutoverAt) {
		return academy.LegacyCapstoneGraph{}, counts, ErrSource
	}
	draft := academy.CapstoneDraft{Title: strings.TrimSpace(stringValue(s.Title)), Description: strings.TrimSpace(stringValue(s.Description)), RepositoryURL: strings.TrimSpace(stringValue(s.Repository)), ArchitectureDiagramURL: capstoneOptionalURL(stringValue(s.Architecture), &counts), LiveDemoURL: capstoneOptionalURL(stringValue(s.Demo), &counts), LinkedInURL: capstoneOptionalURL(stringValue(student.LinkedIn), &counts), GitHubURL: capstoneOptionalURL(stringValue(student.GitHub), &counts)}
	// Published V1 social links are the curated source of truth for a public
	// alumni snapshot; they never cause unrelated private student data to publish.
	var a capstoneAlumniRow
	if p.Disposition == "publish" {
		a = alumni[p.SourceID]
		if stringValue(a.StudentID) != stringValue(s.StudentID) {
			return academy.LegacyCapstoneGraph{}, counts, ErrSource
		}
		draft.LinkedInURL = capstoneOptionalURL(stringValue(a.LinkedIn), &counts)
		draft.GitHubURL = capstoneOptionalURL(stringValue(a.GitHub), &counts)
	}
	project, err := academy.NewCapstone(academy.CapstoneID(capstoneID(c.Config, "capstone_projects", d.SourceID, "academy.capstones")), e, draft, *s.CreatedAt)
	if err != nil {
		return academy.LegacyCapstoneGraph{}, counts, ErrSource
	}
	revision, err := project.Submit(academy.CapstoneRevisionID(capstoneID(c.Config, "capstone_projects", d.SourceID, "academy.capstone_revisions")), *s.CreatedAt)
	if err != nil {
		return academy.LegacyCapstoneGraph{}, counts, ErrSource
	}
	project.Revisions = []academy.CapstoneRevision{revision}
	g := academy.LegacyCapstoneGraph{ExpectedEnrollmentUpdatedAt: d.ExpectedEnrollmentUpdatedAt}
	switch stringValue(s.Status) {
	case "pending":
		if d.ReviewAt != nil || p.Disposition == "publish" {
			return g, counts, ErrSource
		}
	case "needs_revision", "approved":
		if d.ReviewAt == nil || !validRosterEvidence(d.ReviewEvidenceRef) {
			return g, counts, ErrSource
		}
		decision := academy.CapstoneReviewChangesRequested
		if stringValue(s.Status) == "approved" {
			decision = academy.CapstoneReviewApproved
		}
		r, err := project.Review(academy.CapstoneReviewID(capstoneID(c.Config, "capstone_projects", d.SourceID, "academy.capstone_reviews")), academy.UserID(d.ReviewerUserID), decision, strings.TrimSpace(stringValue(s.Feedback)), project.UpdatedAt, *d.ReviewAt)
		if err != nil {
			return g, counts, ErrSource
		}
		project.Reviews = []academy.CapstoneReview{r}
		if decision == academy.CapstoneReviewApproved {
			g.Graduation = &academy.Graduation{ID: academy.GraduationID(capstoneID(c.Config, "capstone_projects", d.SourceID, "academy.graduations")), CapstoneID: project.ID, RevisionID: revision.ID, EnrollmentID: e.ID, CohortID: e.CohortID, CourseID: e.CourseID, UserID: e.UserID, ApprovedByUserID: r.ReviewerUserID, ApprovedAt: r.DecidedAt}
		}
	default:
		return g, counts, ErrSource
	}
	g.Capstone = project
	if p.Disposition == "publish" {
		if g.Graduation == nil {
			return g, counts, ErrSource
		}
		at := a.CreatedAt
		if at == nil {
			if !p.UseCutoverForMissingCreatedAt {
				return g, counts, ErrSource
			}
			at = &c.CutoverAt
			counts.TimestampFallbacks++
		} else if p.UseCutoverForMissingCreatedAt {
			return g, counts, ErrConfig
		}
		if !projectionDate(*at) || at.After(c.CutoverAt) {
			return g, counts, ErrSource
		}
		if strings.TrimSpace(stringValue(a.CohortName)) != cohortName {
			counts.CohortNamesCanonicalized++
		}
		name := strings.TrimSpace(stringValue(student.DisplayName))
		if name == "" {
			name = strings.TrimSpace(strings.TrimSpace(stringValue(student.FirstName)) + " " + strings.TrimSpace(stringValue(student.LastName)))
		}
		g.Alumni = &academy.AlumniProfile{ID: academy.AlumniProfileID(capstoneID(c.Config, "alumni_profiles", p.SourceID, "academy.alumni_profiles")), GraduationID: g.Graduation.ID, EnrollmentID: e.ID, CohortID: e.CohortID, CourseID: e.CourseID, UserID: e.UserID, Slug: strings.ToLower(strings.TrimSpace(stringValue(a.Slug))), DisplayName: name, CohortName: cohortName, CourseName: courseName, CapstoneTitle: draft.Title, CapstoneDescription: draft.Description, ArchitectureDiagramURL: draft.ArchitectureDiagramURL, LiveDemoURL: draft.LiveDemoURL, RepositoryURL: draft.RepositoryURL, LinkedInURL: draft.LinkedInURL, GitHubURL: draft.GitHubURL, Status: academy.AlumniProfilePublished, CreatedAt: *at, UpdatedAt: *at}
	}
	if g.Validate() != nil {
		return g, counts, ErrSource
	}
	return g, counts, nil
}
