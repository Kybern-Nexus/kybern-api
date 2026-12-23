package v1import

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/migration"
	"github.com/google/uuid"
)

const AcademyCatalogueScope = "academy_catalogue"

type AcademyCatalogueReview struct {
	Config
	Cohorts []AcademyCohortReview `json:"cohorts"`
}

type AcademyCohortReview struct {
	SourceID            string              `json:"source_id"`
	EvidenceRef         string              `json:"evidence_ref"`
	Code                string              `json:"code"`
	Description         string              `json:"description"`
	Capacity            int                 `json:"capacity"`
	ApplicationsOpenAt  time.Time           `json:"applications_open_at"`
	ApplicationsCloseAt time.Time           `json:"applications_close_at"`
	StartsAt            time.Time           `json:"starts_at"`
	EndsAt              time.Time           `json:"ends_at"`
	StatusChangedAt     time.Time           `json:"status_changed_at"`
	CompletedAt         *time.Time          `json:"completed_at,omitempty"`
	Course              AcademyCourseReview `json:"course"`
}

type AcademyCourseReview struct {
	LegacyKind          string                    `json:"legacy_kind"`
	Code                string                    `json:"code"`
	Name                string                    `json:"name"`
	Description         string                    `json:"description"`
	TuitionAmountMinor  *int64                    `json:"tuition_amount_minor"`
	Installments        *AcademyInstallmentReview `json:"installments"`
	LeadInstructorID    string                    `json:"lead_instructor_id"`
	CurriculumAuthorID  string                    `json:"curriculum_author_id"`
	DefaultClassMinutes int                       `json:"default_class_minutes"`
	CreatedAt           time.Time                 `json:"created_at"`
}

type AcademyInstallmentReview struct {
	Enabled            *bool `json:"enabled"`
	InitialAmountMinor int64 `json:"initial_amount_minor"`
	Count              int   `json:"count"`
	IntervalDays       int   `json:"interval_days"`
	GraceDays          int   `json:"grace_days"`
}

type VerifiedAcademyCatalogue struct {
	config   AcademyCatalogueReview
	verified bool
}

func VerifyAcademyCatalogue(raw, signature []byte, key ed25519.PublicKey, now time.Time) (VerifiedAcademyCatalogue, error) {
	if len(raw) == 0 || len(raw) > MaxIdentityReviewBytes || len(key) != ed25519.PublicKeySize || len(signature) != ed25519.SignatureSize || !ed25519.Verify(key, raw, signature) || !uniqueFields(raw) {
		return VerifiedAcademyCatalogue{}, ErrConfig
	}
	var c AcademyCatalogueReview
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&c) != nil || d.Decode(new(any)) != io.EOF || c.validate(now) != nil {
		return VerifiedAcademyCatalogue{}, ErrConfig
	}
	return VerifiedAcademyCatalogue{config: c, verified: true}, nil
}

func (c AcademyCatalogueReview) validate(now time.Time) error {
	base := c.Config
	base.Scope = Scope
	if c.Scope != AcademyCatalogueScope || c.Version != 1 || c.BatchSize != 0 || base.validate(now) != nil || c.CutoverAt.After(now) || len(c.Cohorts) == 0 || len(c.Cohorts) > 1000 || int64(len(c.Cohorts)) != c.SourceRows {
		return ErrConfig
	}
	ids, codes := map[string]bool{}, map[string]bool{}
	for _, r := range c.Cohorts {
		n, err := strconv.ParseInt(r.SourceID, 10, 32)
		if err != nil || n <= 0 || strconv.FormatInt(n, 10) != r.SourceID || ids[r.SourceID] || codes[r.Code] || !validRosterEvidence(r.EvidenceRef) {
			return ErrConfig
		}
		ids[r.SourceID] = true
		codes[r.Code] = true
		course := r.Course
		if course.LegacyKind != "devops" || course.TuitionAmountMinor == nil || course.Installments == nil || course.Installments.Enabled == nil || !canonicalUUID(course.LeadInstructorID) || !canonicalUUID(course.CurriculumAuthorID) || academy.ValidateLegacyClassDuration(course.DefaultClassMinutes) != nil || course.CreatedAt.IsZero() || course.CreatedAt.After(c.CutoverAt) {
			return ErrConfig
		}
		if r.StatusChangedAt.IsZero() || r.StatusChangedAt.After(c.CutoverAt) || r.CompletedAt != nil && r.CompletedAt.After(c.CutoverAt) {
			return ErrConfig
		}
		// Model bounds and source-dependent timelines are checked after matching
		// the exact snapshot; no placeholder creation timestamp is invented here.
	}
	return nil
}

type catalogueCandidate struct {
	cohort academy.Cohort
	course academy.Course
	review AcademyCohortReview
}

func (c AcademyCatalogueReview) candidate(r AcademyCohortReview, s legacyCohort) (catalogueCandidate, error) {
	if s.ID == nil || s.Name == nil || s.Status == nil || s.CreatedAt == nil {
		return catalogueCandidate{}, ErrSource
	}
	id := func(kind string) string {
		return uuid.NewSHA1(uuid.MustParse(c.Namespace), []byte("kybern-v1/academy-catalogue/"+kind+"/v1\x00"+r.SourceID)).String()
	}
	status := academy.CohortStatusDraft
	switch *s.Status {
	case "onboarding":
		if !c.CutoverAt.Before(r.ApplicationsCloseAt) {
			status = academy.CohortStatusApplicationsClosed
		} else if !c.CutoverAt.Before(r.ApplicationsOpenAt) {
			status = academy.CohortStatusAcceptingApplications
		}
	case "active":
		status = academy.CohortStatusActive
	case "graduated":
		status = academy.CohortStatusCompleted
	default:
		return catalogueCandidate{}, ErrSource
	}
	cohort := academy.Cohort{ID: academy.CohortID(id("cohort")), Code: r.Code, Name: strings.TrimSpace(*s.Name), Description: r.Description, Capacity: r.Capacity, Status: status, ApplicationsOpenAt: r.ApplicationsOpenAt, ApplicationsCloseAt: r.ApplicationsCloseAt, StartsAt: r.StartsAt, EndsAt: r.EndsAt, StatusChangedAt: r.StatusChangedAt, CompletedAt: r.CompletedAt, CreatedAt: *s.CreatedAt, UpdatedAt: c.CutoverAt}
	if cohort.Validate() != nil {
		return catalogueCandidate{}, ErrConfig
	}
	boundary := cohort.CreatedAt
	switch status {
	case academy.CohortStatusDraft:
		if !cohort.StatusChangedAt.Equal(cohort.CreatedAt) {
			return catalogueCandidate{}, ErrConfig
		}
	case academy.CohortStatusAcceptingApplications:
		boundary = cohort.ApplicationsOpenAt
	case academy.CohortStatusApplicationsClosed:
		boundary = cohort.ApplicationsCloseAt
	case academy.CohortStatusActive:
		boundary = cohort.StartsAt
	case academy.CohortStatusCompleted:
		boundary = cohort.StartsAt
		if !cohort.StatusChangedAt.Equal(*cohort.CompletedAt) {
			return catalogueCandidate{}, ErrConfig
		}
	}
	if cohort.StatusChangedAt.Before(boundary) {
		return catalogueCandidate{}, ErrConfig
	}
	x := r.Course
	i := x.Installments
	if x.CreatedAt.Before(cohort.CreatedAt) {
		return catalogueCandidate{}, ErrConfig
	}
	course := academy.Course{ID: academy.CourseID(id("devops-course")), CohortID: cohort.ID, LeadInstructorAssignmentID: academy.CourseInstructorAssignmentID(id("lead-reference")), Code: x.Code, Name: x.Name, Description: x.Description, TuitionAmountMinor: *x.TuitionAmountMinor, InstallmentTerms: academy.CourseInstallmentTerms{Enabled: *i.Enabled, InitialAmountMinor: i.InitialAmountMinor, Count: i.Count, IntervalDays: i.IntervalDays, GraceDays: i.GraceDays}, Status: academy.CourseStatusDraft, StatusChangedAt: x.CreatedAt, CreatedAt: x.CreatedAt, UpdatedAt: c.CutoverAt}
	if course.Validate() != nil {
		return catalogueCandidate{}, ErrConfig
	}
	return catalogueCandidate{cohort: cohort, course: course, review: r}, nil
}

type AcademyCatalogueReport struct {
	RunID                    string `json:"run_id"`
	Scope                    string `json:"scope"`
	Status                   string `json:"status"`
	Cohorts                  int    `json:"cohorts"`
	CourseConfigurations     int    `json:"course_configurations"`
	RoutingArchiveRows       int64  `json:"routing_archive_rows"`
	CurriculumReviewRequired bool   `json:"curriculum_review_required"`
	InstructorAccessVerified bool   `json:"instructor_access_verified"`
	TargetWritten            bool   `json:"target_written"`
	FullMigrationComplete    bool   `json:"full_migration_complete"`
}

func ValidateAcademyCatalogue(ctx context.Context, v VerifiedAcademyCatalogue, sourceURL, targetURL string) (AcademyCatalogueReport, error) {
	report := AcademyCatalogueReport{Scope: AcademyCatalogueScope, Status: "blocked", CurriculumReviewRequired: true}
	c := v.config
	if !v.verified || c.validate(time.Now()) != nil {
		return report, ErrConfig
	}
	report.RunID = c.RunID
	reviews := map[string]AcademyCohortReview{}
	for _, r := range c.Cohorts {
		reviews[r.SourceID] = r
	}
	var candidates []catalogueCandidate
	inspection, err := inspectAcademyCohortRows(ctx, sourceURL, c.CutoverAt, func(s legacyCohort) error {
		if s.ID == nil {
			return ErrSource
		}
		r, ok := reviews[*s.ID]
		if !ok {
			return ErrSource
		}
		delete(reviews, *s.ID)
		p, err := c.candidate(r, s)
		if err != nil {
			return err
		}
		candidates = append(candidates, p)
		return nil
	})
	if err != nil {
		return report, err
	}
	if len(reviews) != 0 || inspection.InvalidCohorts != 0 || !inspection.Snapshot.matchesPin(c) || inspection.Snapshot.Database != c.SourceDatabase || inspection.Snapshot.Rows != c.SourceRows || inspection.Snapshot.SHA256 != c.SourceSHA256 {
		return report, ErrSource
	}
	if targetURL == "" {
		return report, ErrTarget
	}
	db, err := database.Open(ctx, targetURL)
	if err != nil {
		return report, ErrUnavailable
	}
	defer db.Close()
	err = db.WithinTransaction(ctx, func(tx database.Transaction) error {
		if _, err := tx.Exec(ctx, `SET TRANSACTION ISOLATION LEVEL REPEATABLE READ, READ ONLY`); err != nil {
			return ErrUnavailable
		}
		for _, permission := range []string{identity.PermissionImportLegacyPrincipals, academy.PermissionCohortAdminister, academy.PermissionCourseAdminister} {
			if err := checkTargetPermission(ctx, tx, c.Config, permission); err != nil {
				return err
			}
		}
		for _, p := range candidates {
			for _, entity := range []string{"academy.cohorts", "academy.courses"} {
				_, err := migration.NewLegacyIDRepository(tx).Lookup(ctx, migration.LegacyIDKey{SourceSystem: "kybern_v1", SourceEntity: "cohorts", SourceID: p.review.SourceID, TargetEntity: entity})
				if err == nil {
					return ErrConflict
				}
				if !errors.Is(err, migration.ErrLegacyIDMappingNotFound) {
					return ErrUnavailable
				}
			}
			for _, id := range []string{p.review.Course.LeadInstructorID, p.review.Course.CurriculumAuthorID} {
				imported, _, err := identity.InspectLegacySubject(ctx, tx, identity.UserID(id))
				if err != nil {
					return ErrUnavailable
				}
				if !imported {
					return ErrConflict
				}
			}
			exists, err := academy.LegacyCatalogueConflict(ctx, tx, p.cohort, p.course)
			if err != nil {
				return ErrUnavailable
			}
			if exists {
				return ErrConflict
			}
		}
		return checkTargetPermission(ctx, tx, c.Config, academy.PermissionCohortAdminister)
	})
	if err != nil {
		return report, safeError(ctx, err)
	}
	report.Status = "configuration_validated_read_only"
	report.Cohorts = len(candidates)
	report.CourseConfigurations = len(candidates)
	report.RoutingArchiveRows = inspection.RoutingArchiveRows
	return report, nil
}
