package v1import

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"io"
	"time"

	"github.com/Kybern-Nexus/kybern-api/internal/academy"
	"github.com/Kybern-Nexus/kybern-api/internal/identity"
	"github.com/Kybern-Nexus/kybern-api/internal/platform/database"
)

// AcademyCurriculumReview is an explicit migration-time attestation, not a
// reconstruction of approval/assignment history absent from V1.
type AcademyCurriculumReview struct {
	Version               int                         `json:"version"`
	Scope                 string                      `json:"scope"`
	ApprovalKind          string                      `json:"approval_kind"`
	ApprovedAt            time.Time                   `json:"approved_at"`
	Catalogue             AcademyCatalogueReview      `json:"catalogue"`
	CurriculumRows        int64                       `json:"curriculum_rows"`
	CurriculumSHA256      string                      `json:"curriculum_sha256"`
	Approvals             []AcademyCurriculumApproval `json:"approvals"`
	Archive               *AcademyArchiveProof        `json:"archive,omitempty"`
	DeferredHistoryPolicy string                      `json:"deferred_history_policy,omitempty"`
}

type AcademyCurriculumApproval struct {
	SourceID                     string `json:"source_id"`
	EvidenceRef                  string `json:"evidence_ref"`
	AuthorAssignmentRole         string `json:"author_assignment_role"`
	ConfirmInstructorAssignments *bool  `json:"confirm_instructor_assignments"`
	ApproveCurriculum            *bool  `json:"approve_curriculum"`
}

type VerifiedAcademyCurriculumReview struct {
	config              AcademyCurriculumReview
	verified            bool
	raw, signature, key []byte
}

func VerifyAcademyCurriculumReview(raw, signature []byte, key ed25519.PublicKey, now time.Time) (VerifiedAcademyCurriculumReview, error) {
	if len(raw) == 0 || len(raw) > MaxIdentityReviewBytes || len(key) != ed25519.PublicKeySize || len(signature) != ed25519.SignatureSize || !ed25519.Verify(key, raw, signature) || !uniqueFields(raw) {
		return VerifiedAcademyCurriculumReview{}, ErrConfig
	}
	var c AcademyCurriculumReview
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&c) != nil || d.Decode(new(any)) != io.EOF || c.validate(now) != nil {
		return VerifiedAcademyCurriculumReview{}, ErrConfig
	}
	return VerifiedAcademyCurriculumReview{config: c, verified: true, raw: bytes.Clone(raw), signature: bytes.Clone(signature), key: bytes.Clone(key)}, nil
}

func (c AcademyCurriculumReview) validate(now time.Time) error {
	if (c.Version < 1 || c.Version > 5) || c.Scope != "academy_curriculum_review" || c.ApprovalKind != "migration_time" || c.Catalogue.validate(now) != nil || !c.ApprovedAt.After(c.Catalogue.CutoverAt) || c.ApprovedAt.After(now) || !c.ApprovedAt.Before(c.Catalogue.ExpiresAt) || c.CurriculumRows < 1 || c.CurriculumRows > 10000 || len(c.Approvals) != len(c.Catalogue.Cohorts) {
		return ErrConfig
	}
	if c.Version == 4 || c.Version == 5 {
		if c.Archive == nil || c.Archive.validate() != nil {
			return ErrConfig
		}
	} else if c.Archive != nil {
		return ErrConfig
	}
	if c.Version == 5 && c.DeferredHistoryPolicy != DeferredAcademyHistoryPolicy || c.Version != 5 && c.DeferredHistoryPolicy != "" {
		return ErrConfig
	}
	h, err := hex.DecodeString(c.CurriculumSHA256)
	if err != nil || len(h) != 32 || hex.EncodeToString(h) != c.CurriculumSHA256 {
		return ErrConfig
	}
	pending := map[string]bool{}
	roles := map[string]string{}
	for _, r := range c.Catalogue.Cohorts {
		// The current approving actor may not approve their own curriculum.
		if r.Course.CurriculumAuthorID == c.Catalogue.ActorID {
			return ErrConfig
		}
		pending[r.SourceID] = true
		roles[r.SourceID] = "assistant"
		if r.Course.CurriculumAuthorID == r.Course.LeadInstructorID {
			roles[r.SourceID] = "lead"
		}
	}
	for _, r := range c.Approvals {
		if !pending[r.SourceID] || r.AuthorAssignmentRole != roles[r.SourceID] || !validRosterEvidence(r.EvidenceRef) || r.ConfirmInstructorAssignments == nil || !*r.ConfirmInstructorAssignments || r.ApproveCurriculum == nil || !*r.ApproveCurriculum {
			return ErrConfig
		}
		delete(pending, r.SourceID)
	}
	if len(pending) != 0 {
		return ErrConfig
	}
	return nil
}

type AcademyCurriculumReviewReport struct {
	RunID                           string `json:"run_id"`
	Status                          string `json:"status"`
	ApprovalKind                    string `json:"approval_kind"`
	Cohorts                         int    `json:"cohorts"`
	Weeks                           int64  `json:"weeks"`
	InstructorEligibilityVerified   bool   `json:"instructor_eligibility_verified"`
	MigrationApprovalValidated      bool   `json:"migration_approval_validated"`
	HistoricalApprovalReconstructed bool   `json:"historical_approval_reconstructed"`
	ApprovalRecordWritten           bool   `json:"approval_record_written"`
	ApprovalRecordReplayed          bool   `json:"approval_record_replayed"`
	InstructorAccessGranted         bool   `json:"instructor_access_granted"`
	TargetWritten                   bool   `json:"target_written"`
	FullMigrationComplete           bool   `json:"full_migration_complete"`
	ArchiveProofVerified            bool   `json:"archive_proof_verified"`
	RoutingArchiveRows              int64  `json:"routing_archive_rows"`
	TranscriptArchiveRows           int64  `json:"transcript_archive_rows"`
	RecordingReviewRows             int64  `json:"recording_review_rows"`
	AssignmentReviewRows            int64  `json:"assignment_review_rows"`
	DueDateReviewRows               int64  `json:"due_date_review_rows"`
	DeferredHistoryFieldsPreserved  int64  `json:"deferred_history_fields_preserved"`
	LearningHistoryImported         bool   `json:"learning_history_imported"`
}

func ValidateAcademyCurriculumReview(ctx context.Context, v VerifiedAcademyCurriculumReview, sourceURL, targetURL string) (AcademyCurriculumReviewReport, error) {
	r := AcademyCurriculumReviewReport{Status: "blocked", ApprovalKind: "migration_time"}
	c := v.config
	if !v.verified || c.validate(time.Now()) != nil {
		return r, ErrConfig
	}
	r.RunID = c.Catalogue.RunID
	catalogue, err := ValidateAcademyCatalogue(ctx, VerifiedAcademyCatalogue{config: c.Catalogue, verified: true}, sourceURL, targetURL)
	if err != nil {
		return r, err
	}
	content, err := InspectAcademyCurriculum(ctx, sourceURL, c.Catalogue.CutoverAt)
	if err != nil {
		return r, err
	}
	if !content.Snapshot.matchesPin(c.Catalogue) || content.Snapshot.Database != c.Catalogue.SourceDatabase || content.Snapshot.Rows != c.CurriculumRows || content.Snapshot.SHA256 != c.CurriculumSHA256 || content.Cohorts != len(c.Catalogue.Cohorts) || content.InvalidWeeks != 0 || content.EmptyCohorts != 0 || content.NoncontiguousCohorts != 0 {
		return r, ErrSource
	}
	db, err := database.Open(ctx, targetURL)
	if err != nil {
		return r, ErrUnavailable
	}
	defer db.Close()
	err = db.WithinTransaction(ctx, func(tx database.Transaction) error {
		if _, err := tx.Exec(ctx, `SET TRANSACTION ISOLATION LEVEL REPEATABLE READ, READ ONLY`); err != nil {
			return ErrUnavailable
		}
		for _, p := range []string{identity.PermissionImportLegacyPrincipals, academy.PermissionCohortAdminister, academy.PermissionCourseAdminister, academy.PermissionCurriculumReview} {
			if err := checkTargetPermission(ctx, tx, c.Catalogue.Config, p); err != nil {
				return err
			}
		}
		authorizer, err := identity.NewPostgreSQLAuthorizationService(tx)
		if err != nil {
			return ErrUnavailable
		}
		seen := map[string]bool{}
		for _, cohort := range c.Catalogue.Cohorts {
			for _, id := range []string{cohort.Course.LeadInstructorID, cohort.Course.CurriculumAuthorID} {
				if seen[id] {
					continue
				}
				seen[id] = true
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
		return nil
	})
	if err != nil {
		return r, safeError(ctx, err)
	}
	r.Status = "migration_approval_validated_read_only"
	r.Cohorts = len(c.Approvals)
	r.Weeks = content.Snapshot.Rows
	r.InstructorEligibilityVerified = true
	r.MigrationApprovalValidated = true
	r.RoutingArchiveRows = catalogue.RoutingArchiveRows
	r.TranscriptArchiveRows = content.TranscriptArchiveRows
	r.RecordingReviewRows = content.RecordingReviewRows
	r.AssignmentReviewRows = content.AssignmentReviewRows
	r.DueDateReviewRows = content.DueDateReviewRows
	return r, nil
}
