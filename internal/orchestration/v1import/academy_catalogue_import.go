package v1import

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
	"github.com/google/uuid"
)

type academyImportCandidate struct {
	graph    academy.LegacyCatalogueGraph
	mappings []migration.LegacyIDMappingRequest
}

// ApplyAcademyCatalogue requires a fresh version-3/4/5 signature over the same
// configuration as an existing version-2 approval. Neither review nor recording
// permission alone silently upgrades an earlier signature to access grants.
func ApplyAcademyCatalogue(ctx context.Context, v VerifiedAcademyCurriculumReview, sourceURL, targetURL string) (AcademyCurriculumReviewReport, error) {
	return ApplyAcademyCatalogueWithArchive(ctx, v, sourceURL, targetURL, "", nil)
}

// ApplyAcademyCatalogueWithArchive accepts explicit v4/v5 archive proof.
// V3/v4 keep their original blockers. V5 additionally requires a signed
// preservation policy; it never represents native learning-history completion.
func ApplyAcademyCatalogueWithArchive(ctx context.Context, v VerifiedAcademyCurriculumReview, sourceURL, targetURL, archiveDirectory string, encryptionKey []byte) (AcademyCurriculumReviewReport, error) {
	r := AcademyCurriculumReviewReport{Status: "blocked", ApprovalKind: "migration_time"}
	c := v.config
	if !v.verified || (c.Version != 3 && c.Version != 4 && c.Version != 5) || c.validate(time.Now()) != nil {
		return r, ErrConfig
	}
	r.RunID = c.Catalogue.RunID
	// Materialize only the bounded rows hashed by each repeatable-read source
	// snapshot. Both must match their separately approved exact digests.
	byID := map[string]AcademyCohortReview{}
	for _, co := range c.Catalogue.Cohorts {
		byID[co.SourceID] = co
	}
	var catalogue []catalogueCandidate
	var archiveRecords []archiveRecord
	si, err := inspectAcademyCohortRows(ctx, sourceURL, c.Catalogue.CutoverAt, func(s legacyCohort) error {
		if s.ID == nil {
			return ErrSource
		}
		co, ok := byID[*s.ID]
		if !ok {
			return ErrSource
		}
		delete(byID, *s.ID)
		p, e := c.Catalogue.candidate(co, s)
		if e != nil {
			return e
		}
		catalogue = append(catalogue, p)
		if s.TelegramChatID != nil {
			archiveRecords = append(archiveRecords, archiveRecord{Entity: "cohorts", SourceID: *s.ID, Field: "telegram_chat_id", Value: *s.TelegramChatID})
		}
		return nil
	})
	if err != nil {
		return r, err
	}
	if len(byID) != 0 || si.InvalidCohorts != 0 || !si.Snapshot.matchesPin(c.Catalogue) || si.Snapshot.Database != c.Catalogue.SourceDatabase || si.Snapshot.Rows != c.Catalogue.SourceRows || si.Snapshot.SHA256 != c.Catalogue.SourceSHA256 {
		return r, ErrSource
	}
	weeks := map[string][]legacyCurriculumWeek{}
	ci, err := inspectAcademyCurriculumRows(ctx, sourceURL, c.Catalogue.CutoverAt, func(w legacyCurriculumWeek) error {
		weeks[stringValue(w.CohortID)] = append(weeks[stringValue(w.CohortID)], w)
		archiveRecords = append(archiveRecords, academyWeekArchiveRecords(w, c.Version == 5)...)
		return nil
	})
	if err != nil {
		return r, err
	}
	if !ci.Snapshot.matchesPin(c.Catalogue) || ci.Snapshot.Database != c.Catalogue.SourceDatabase || ci.Snapshot.Rows != c.CurriculumRows || ci.Snapshot.SHA256 != c.CurriculumSHA256 || ci.InvalidWeeks != 0 || ci.EmptyCohorts != 0 || ci.NoncontiguousCohorts != 0 || ci.Cohorts != len(catalogue) {
		return r, ErrSource
	}
	r.RoutingArchiveRows = si.RoutingArchiveRows
	r.TranscriptArchiveRows = ci.TranscriptArchiveRows
	r.RecordingReviewRows = ci.RecordingReviewRows
	r.AssignmentReviewRows = ci.AssignmentReviewRows
	r.DueDateReviewRows = ci.DueDateReviewRows
	// Never acknowledge fields that cannot be preserved. V5 permits only the
	// separately signed restricted-preservation path, not fabricated native rows.
	if (c.Version != 5 && r.RecordingReviewRows+r.AssignmentReviewRows+r.DueDateReviewRows != 0) || (c.Version == 3 && r.RoutingArchiveRows+r.TranscriptArchiveRows != 0) {
		return r, ErrSource
	}
	checkArchive := func() error {
		if c.Version == 4 || c.Version == 5 {
			return verifyCatalogueArchive(c, archiveDirectory, encryptionKey, v.key, archiveRecords, time.Now())
		}
		return nil
	}
	if err := checkArchive(); err != nil {
		return r, err
	}
	var candidates []academyImportCandidate
	for _, p := range catalogue {
		candidate, e := c.importCandidate(p, weeks[p.review.SourceID])
		if e != nil {
			return r, e
		}
		candidates = append(candidates, candidate)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	db, err := database.Open(ctx, targetURL)
	if err != nil {
		return r, ErrUnavailable
	}
	defer db.Close()
	replayed := false
	err = db.WithinTransaction(ctx, func(tx database.Transaction) error {
		if _, e := tx.Exec(ctx, `SET LOCAL lock_timeout='3s'; SET LOCAL statement_timeout='20s'`); e != nil {
			return ErrUnavailable
		}
		if e := identity.LockMigrationAuthorization(ctx, tx); e != nil {
			return ErrUnavailable
		}
		check := func() error {
			for _, p := range []string{identity.PermissionImportLegacyPrincipals, academy.PermissionCohortAdminister, academy.PermissionCourseAdminister, academy.PermissionCurriculumReview, academy.PermissionRecordMigrationApproval} {
				if e := checkTargetPermission(ctx, tx, c.Catalogue.Config, p); e != nil {
					return e
				}
			}
			if e := c.validate(time.Now()); e != nil {
				return e
			}
			return checkArchive()
		}
		if e := check(); e != nil {
			return e
		}
		raw, sig, key, e := academy.ReadMigrationApproval(ctx, tx, c.Catalogue.RunID)
		if e != nil {
			return academyImportError(e)
		}
		prior, e := VerifyAcademyCurriculumReview(raw, sig, key, time.Now())
		if e != nil || prior.config.Version != 2 || !bytes.Equal(key, v.key) {
			return ErrConflict
		}
		expected := c
		expected.Version = 2
		expected.Archive = nil
		expected.DeferredHistoryPolicy = ""
		a, _ := json.Marshal(expected)
		b, _ := json.Marshal(prior.config)
		if !bytes.Equal(a, b) {
			return ErrConflict
		}
		if e := academy.LockLegacyCatalogue(ctx, tx); e != nil {
			return ErrUnavailable
		}
		journal := migration.NewImportJournal(tx)
		digest := sha256.Sum256(append([]byte("kybern/academy-catalogue/apply/v"+strconv.Itoa(c.Version)+"\x00"), v.raw...))
		progress, e := journal.Start(ctx, migration.ImportIntent{RunID: c.Catalogue.RunID, Scope: "academy_catalogue", Digest: digest, SourceRows: int64(len(candidates)), BatchSize: len(candidates)})
		if e != nil {
			return journalError(e)
		}
		if progress.Processed != 0 && (!progress.Completed || progress.Processed != int64(len(candidates))) {
			return ErrConflict
		}
		replayed = progress.Completed
		// Completed replay is not a new grant: preserve revocations/suspensions.
		// Initial writes require current eligible owners under the auth lock.
		if !replayed {
			auth, e := identity.NewPostgreSQLAuthorizationService(tx)
			if e != nil {
				return ErrUnavailable
			}
			for _, co := range c.Catalogue.Cohorts {
				for _, id := range []string{co.Course.LeadInstructorID, co.Course.CurriculumAuthorID} {
					imported, active, e := identity.InspectLegacySubject(ctx, tx, identity.UserID(id))
					if e != nil {
						return ErrUnavailable
					}
					if !imported || !active {
						return ErrConflict
					}
					allowed, e := auth.HasPermission(ctx, identity.UserID(id), academy.PermissionCurriculumManage)
					if e != nil {
						return ErrUnavailable
					}
					if !allowed {
						return ErrConflict
					}
				}
			}
		}
		repo := migration.NewLegacyIDRepository(tx)
		for _, p := range candidates {
			for _, m := range p.mappings {
				stored, e := repo.Lookup(ctx, m.Key)
				if replayed {
					if e != nil || stored.LegacyIDMappingRequest != m {
						return ErrConflict
					}
				} else if e == nil {
					return ErrConflict
				} else if !errors.Is(e, migration.ErrLegacyIDMappingNotFound) {
					return ErrUnavailable
				}
			}
			if replayed {
				present, e := academy.LegacyCataloguePresent(ctx, tx, p.graph)
				if e != nil {
					return ErrUnavailable
				}
				if !present {
					return ErrConflict
				}
				continue
			}
			if e := academy.ImportLegacyCatalogue(ctx, tx, p.graph); e != nil {
				return academyImportError(e)
			}
			for _, m := range p.mappings {
				resolution, e := repo.Resolve(ctx, m)
				if e != nil || resolution.Replayed {
					return ErrConflict
				}
			}
		}
		if !replayed {
			if _, e := journal.Advance(ctx, c.Catalogue.RunID, progress, int64(len(candidates)), 0); e != nil {
				return journalError(e)
			}
			if e := journal.Complete(ctx, c.Catalogue.RunID); e != nil {
				return journalError(e)
			}
		}
		return check()
	})
	if err != nil {
		return r, safeError(ctx, err)
	}
	r.Status = "catalogue_imported"
	if replayed {
		r.Status = "catalogue_replayed"
	}
	r.Cohorts = len(candidates)
	r.Weeks = ci.Snapshot.Rows
	r.MigrationApprovalValidated = true
	r.ArchiveProofVerified = c.Version == 4 || c.Version == 5
	if c.Version == 5 {
		for _, a := range archiveRecords {
			if a.Field == "recording_url" || a.Field == "assignment_instructions" || a.Field == "assignment_due_date" {
				r.DeferredHistoryFieldsPreserved++
			}
		}
	}
	r.TargetWritten = !replayed
	r.InstructorAccessGranted = !replayed
	r.InstructorEligibilityVerified = !replayed
	return r, nil
}

func (c AcademyCurriculumReview) importCandidate(p catalogueCandidate, rows []legacyCurriculumWeek) (academyImportCandidate, error) {
	out := academyImportCandidate{}
	id := func(kind, source string) string {
		return uuid.NewSHA1(uuid.MustParse(c.Catalogue.Namespace), []byte("kybern-v1/academy-catalogue/"+kind+"/v1\x00"+source)).String()
	}
	at := c.ApprovedAt.Truncate(time.Microsecond)
	lead, e := academy.NewCourseInstructorAssignment(p.course.LeadInstructorAssignmentID, p.course.ID, academy.UserID(p.review.Course.LeadInstructorID), academy.CourseInstructorRoleLead, academy.UserID(c.Catalogue.ActorID), at)
	if e != nil {
		return out, ErrConfig
	}
	assignments := []academy.CourseInstructorAssignment{lead}
	author := lead
	if p.review.Course.CurriculumAuthorID != p.review.Course.LeadInstructorID {
		author, e = academy.NewCourseInstructorAssignment(academy.CourseInstructorAssignmentID(id("author-reference", p.review.SourceID)), p.course.ID, academy.UserID(p.review.Course.CurriculumAuthorID), academy.CourseInstructorRoleAssistant, academy.UserID(c.Catalogue.ActorID), at)
		if e != nil {
			return out, ErrConfig
		}
		assignments = append(assignments, author)
	}
	version, e := academy.NewCurriculumVersion(academy.CurriculumVersionID(id("curriculum", p.review.SourceID)), p.course, author, 1, at)
	if e != nil {
		return out, ErrConfig
	}
	if e = version.Submit(author, at); e != nil {
		return out, ErrConfig
	}
	review, e := version.Approve(academy.CurriculumReviewID(id("migration-review", p.review.SourceID)), academy.UserID(c.Catalogue.ActorID), at)
	if e != nil {
		return out, ErrConfig
	}
	if e = p.course.Publish(version, at); e != nil {
		return out, ErrConfig
	}
	if p.cohort.Status == academy.CohortStatusCompleted {
		if e = p.course.Archive(at); e != nil {
			return out, ErrConfig
		}
	}
	mapID := func(entity, source, target, targetID string, method migration.LegacyIDMappingMethod) {
		out.mappings = append(out.mappings, migration.LegacyIDMappingRequest{Key: migration.LegacyIDKey{SourceSystem: "kybern_v1", SourceEntity: entity, SourceID: source, TargetEntity: target}, TargetID: targetID, Method: method, CreatedByRunID: c.Catalogue.RunID})
	}
	mapID("cohorts", p.review.SourceID, "academy.cohorts", string(p.cohort.ID), migration.LegacyIDMappingGenerated)
	mapID("cohorts", p.review.SourceID, "academy.courses", string(p.course.ID), migration.LegacyIDMappingSynthetic)
	mapID("cohorts", p.review.SourceID, "academy.curriculum_versions", string(version.ID), migration.LegacyIDMappingSynthetic)
	var weeks []academy.CurriculumWeek
	for _, w := range rows {
		created := w.CreatedAt
		if created == nil {
			created = &p.cohort.CreatedAt
		}
		updated := w.UpdatedAt
		if updated == nil {
			updated = created
		}
		position, e := strconv.Atoi(stringValue(w.Position))
		if e != nil {
			return out, ErrSource
		}
		week := academy.CurriculumWeek{ID: academy.CurriculumWeekID(id("week", *w.ID)), CurriculumVersionID: version.ID, Position: position, Title: strings.TrimSpace(*w.Title), CreatedAt: *created, UpdatedAt: *updated}
		var links []struct {
			Title string `json:"title"`
			URL   string `json:"url"`
		}
		if json.Unmarshal([]byte(*w.Materials), &links) != nil {
			return out, ErrSource
		}
		for i, l := range links {
			week.Materials = append(week.Materials, academy.CurriculumMaterial{ID: academy.CurriculumMaterialID(id("material", *w.ID+":"+strconv.Itoa(i+1))), WeekID: week.ID, Position: i + 1, Kind: academy.CurriculumMaterialKindLink, Title: strings.TrimSpace(l.Title), URL: strings.TrimSpace(l.URL), CreatedAt: *created, UpdatedAt: *updated})
		}
		weeks = append(weeks, week)
		mapID("cohort_weeks", *w.ID, "academy.curriculum_weeks", string(week.ID), migration.LegacyIDMappingGenerated)
	}
	sort.Slice(weeks, func(i, j int) bool { return weeks[i].Position < weeks[j].Position })
	content, e := academy.NewCurriculumContent(version.ID, weeks, at)
	if e != nil {
		return out, ErrSource
	}
	out.graph = academy.LegacyCatalogueGraph{Cohort: p.cohort, Course: p.course, Assignments: assignments, Version: version, Review: review, Content: content}
	if out.graph.Validate() != nil {
		return out, ErrConfig
	}
	return out, nil
}

func academyImportError(err error) error {
	if errors.Is(err, academy.ErrAdministrationConflict) || errors.Is(err, academy.ErrInvalidModel) {
		return ErrConflict
	}
	return ErrUnavailable
}
