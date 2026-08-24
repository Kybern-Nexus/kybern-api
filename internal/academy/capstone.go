package academy

import (
	"net/url"
	"strings"
	"time"
	"unicode"
)

const maximumCapstoneRevisions = 20

type CapstoneStatus string

const (
	CapstoneStatusDraft            CapstoneStatus = "draft"
	CapstoneStatusSubmitted        CapstoneStatus = "submitted"
	CapstoneStatusChangesRequested CapstoneStatus = "changes_requested"
	CapstoneStatusApproved         CapstoneStatus = "approved"
)

func (value CapstoneStatus) String() string { return string(value) }

type CapstoneReviewDecision string

const (
	CapstoneReviewChangesRequested CapstoneReviewDecision = "changes_requested"
	CapstoneReviewApproved         CapstoneReviewDecision = "approved"
)

func (value CapstoneReviewDecision) String() string { return string(value) }

type AlumniProfileStatus string

const (
	AlumniProfilePublished   AlumniProfileStatus = "published"
	AlumniProfileUnpublished AlumniProfileStatus = "unpublished"
)

func (value AlumniProfileStatus) String() string { return string(value) }

type CapstoneDraft struct {
	Title                  string
	Description            string
	ArchitectureDiagramURL string
	LiveDemoURL            string
	RepositoryURL          string
	LinkedInURL            string
	GitHubURL              string
}

type Capstone struct {
	ID           CapstoneID
	EnrollmentID EnrollmentID
	CohortID     CohortID
	CourseID     CourseID
	UserID       UserID
	CapstoneDraft
	Status            CapstoneStatus
	RevisionCount     int
	CurrentRevisionID *CapstoneRevisionID
	SubmittedAt       *time.Time
	ReviewedAt        *time.Time
	CreatedAt         time.Time
	UpdatedAt         time.Time
	Revisions         []CapstoneRevision
	Reviews           []CapstoneReview
}

type CapstoneRevision struct {
	ID             CapstoneRevisionID
	CapstoneID     CapstoneID
	RevisionNumber int
	CapstoneDraft
	SubmittedAt time.Time
}

type CapstoneReview struct {
	ID             CapstoneReviewID
	CapstoneID     CapstoneID
	RevisionID     CapstoneRevisionID
	ReviewerUserID UserID
	Decision       CapstoneReviewDecision
	Feedback       string
	DecidedAt      time.Time
}

type Graduation struct {
	ID               GraduationID
	CapstoneID       CapstoneID
	RevisionID       CapstoneRevisionID
	EnrollmentID     EnrollmentID
	CohortID         CohortID
	CourseID         CourseID
	UserID           UserID
	ApprovedByUserID UserID
	ApprovedAt       time.Time
}

type AlumniProfile struct {
	ID                     AlumniProfileID
	GraduationID           GraduationID
	EnrollmentID           EnrollmentID
	CohortID               CohortID
	CourseID               CourseID
	UserID                 UserID
	Slug                   string
	DisplayName            string
	CohortName             string
	CourseName             string
	CapstoneTitle          string
	CapstoneDescription    string
	ArchitectureDiagramURL string
	LiveDemoURL            string
	RepositoryURL          string
	LinkedInURL            string
	GitHubURL              string
	Status                 AlumniProfileStatus
	UnpublishedReason      string
	UnpublishedByUserID    *UserID
	UnpublishedAt          *time.Time
	CreatedAt              time.Time
	UpdatedAt              time.Time
}

func NewCapstone(id CapstoneID, enrollment Enrollment, draft CapstoneDraft, at time.Time) (Capstone, error) {
	value := Capstone{ID: id, EnrollmentID: enrollment.ID, CohortID: enrollment.CohortID, CourseID: enrollment.CourseID, UserID: enrollment.UserID, CapstoneDraft: draft, Status: CapstoneStatusDraft, CreatedAt: at, UpdatedAt: at}
	if err := value.Validate(); err != nil {
		return Capstone{}, err
	}
	return value, nil
}

func (value *Capstone) SaveDraft(draft CapstoneDraft, expected, at time.Time) error {
	if value == nil {
		return invalidField("capstone", "is required")
	}
	if !expected.Equal(value.UpdatedAt) {
		return ErrConcurrentCapstoneUpdate
	}
	if value.Status != CapstoneStatusDraft && value.Status != CapstoneStatusChangesRequested {
		return ErrCapstoneConflict
	}
	if at.Before(value.UpdatedAt) {
		return invalidField("updated_at", "must not precede the current value")
	}
	value.CapstoneDraft, value.UpdatedAt = draft, at
	return value.Validate()
}

func (value *Capstone) Submit(revisionID CapstoneRevisionID, at time.Time) (CapstoneRevision, error) {
	if value == nil {
		return CapstoneRevision{}, invalidField("capstone", "is required")
	}
	if value.Status != CapstoneStatusDraft && value.Status != CapstoneStatusChangesRequested {
		return CapstoneRevision{}, ErrCapstoneConflict
	}
	if value.RevisionCount >= maximumCapstoneRevisions {
		return CapstoneRevision{}, ErrCapstoneConflict
	}
	if err := validateCapstoneDraft(value.CapstoneDraft); err != nil {
		return CapstoneRevision{}, err
	}
	revision := CapstoneRevision{ID: revisionID, CapstoneID: value.ID, RevisionNumber: value.RevisionCount + 1, CapstoneDraft: value.CapstoneDraft, SubmittedAt: at}
	if err := revision.Validate(); err != nil {
		return CapstoneRevision{}, err
	}
	value.Status, value.RevisionCount, value.CurrentRevisionID = CapstoneStatusSubmitted, revision.RevisionNumber, &revision.ID
	value.SubmittedAt, value.ReviewedAt, value.UpdatedAt = &at, nil, at
	return revision, value.Validate()
}

func (value *Capstone) Review(reviewID CapstoneReviewID, actor UserID, decision CapstoneReviewDecision, feedback string, expected, at time.Time) (CapstoneReview, error) {
	if value == nil {
		return CapstoneReview{}, invalidField("capstone", "is required")
	}
	if !expected.Equal(value.UpdatedAt) {
		return CapstoneReview{}, ErrConcurrentCapstoneUpdate
	}
	if value.Status != CapstoneStatusSubmitted || value.CurrentRevisionID == nil {
		return CapstoneReview{}, ErrCapstoneConflict
	}
	review := CapstoneReview{ID: reviewID, CapstoneID: value.ID, RevisionID: *value.CurrentRevisionID, ReviewerUserID: actor, Decision: decision, Feedback: feedback, DecidedAt: at}
	if err := review.Validate(); err != nil {
		return CapstoneReview{}, err
	}
	if decision == CapstoneReviewApproved {
		value.Status = CapstoneStatusApproved
	} else {
		value.Status = CapstoneStatusChangesRequested
	}
	value.ReviewedAt, value.UpdatedAt = &at, at
	return review, value.Validate()
}

func (value Capstone) Validate() error {
	if err := validateCapstoneID(value.ID); err != nil {
		return err
	}
	if err := validateEnrollmentID(value.EnrollmentID); err != nil {
		return err
	}
	if err := validateCohortID(value.CohortID); err != nil {
		return err
	}
	if err := validateCourseID(value.CourseID); err != nil {
		return err
	}
	if err := validateUserID("user_id", value.UserID); err != nil {
		return err
	}
	if err := validateCapstoneDraft(value.CapstoneDraft); err != nil {
		return err
	}
	if err := validateTimeline(value.CreatedAt, value.UpdatedAt); err != nil {
		return err
	}
	if value.RevisionCount < 0 || value.RevisionCount > maximumCapstoneRevisions {
		return invalidField("revision_count", "must be between 0 and 20")
	}
	switch value.Status {
	case CapstoneStatusDraft:
		if value.RevisionCount != 0 || value.CurrentRevisionID != nil || value.SubmittedAt != nil || value.ReviewedAt != nil {
			return invalidField("capstone_status", "conflicts with draft lifecycle")
		}
	case CapstoneStatusSubmitted:
		if value.RevisionCount == 0 || value.CurrentRevisionID == nil || value.SubmittedAt == nil || value.ReviewedAt != nil {
			return invalidField("capstone_status", "conflicts with submitted lifecycle")
		}
	case CapstoneStatusChangesRequested, CapstoneStatusApproved:
		if value.RevisionCount == 0 || value.CurrentRevisionID == nil || value.SubmittedAt == nil || value.ReviewedAt == nil {
			return invalidField("capstone_status", "conflicts with reviewed lifecycle")
		}
	default:
		return invalidField("capstone_status", "is unsupported")
	}
	return nil
}

func (value CapstoneRevision) Validate() error {
	if err := validateCapstoneRevisionID(value.ID); err != nil {
		return err
	}
	if err := validateCapstoneID(value.CapstoneID); err != nil {
		return err
	}
	if value.RevisionNumber < 1 || value.RevisionNumber > maximumCapstoneRevisions {
		return invalidField("revision_number", "must be between 1 and 20")
	}
	if value.SubmittedAt.IsZero() {
		return invalidField("submitted_at", "is required")
	}
	return validateCapstoneDraft(value.CapstoneDraft)
}

func (value CapstoneReview) Validate() error {
	if err := validateCapstoneReviewID(value.ID); err != nil {
		return err
	}
	if err := validateCapstoneID(value.CapstoneID); err != nil {
		return err
	}
	if err := validateCapstoneRevisionID(value.RevisionID); err != nil {
		return err
	}
	if err := validateUserID("reviewer_user_id", value.ReviewerUserID); err != nil {
		return err
	}
	if value.Decision != CapstoneReviewChangesRequested && value.Decision != CapstoneReviewApproved {
		return invalidField("decision", "is unsupported")
	}
	if err := validateText("feedback", value.Feedback, value.Decision == CapstoneReviewChangesRequested, 4000); err != nil {
		return err
	}
	if value.DecidedAt.IsZero() {
		return invalidField("decided_at", "is required")
	}
	return nil
}

func (value *AlumniProfile) Unpublish(actor UserID, reason string, expected, at time.Time) error {
	if value == nil {
		return invalidField("alumni_profile", "is required")
	}
	if value.Status != AlumniProfilePublished {
		return ErrAlumniConflict
	}
	if !expected.Equal(value.UpdatedAt) {
		return ErrConcurrentCapstoneUpdate
	}
	if err := validateReason("unpublished_reason", reason); err != nil {
		return err
	}
	value.Status, value.UnpublishedReason, value.UnpublishedByUserID, value.UnpublishedAt, value.UpdatedAt = AlumniProfileUnpublished, reason, &actor, &at, at
	return nil
}

func validateCapstoneDraft(value CapstoneDraft) error {
	if err := validateText("capstone_title", value.Title, true, 200); err != nil {
		return err
	}
	if err := validateText("capstone_description", value.Description, true, 10000); err != nil {
		return err
	}
	for field, candidate := range map[string]string{"architecture_diagram_url": value.ArchitectureDiagramURL, "live_demo_url": value.LiveDemoURL, "repository_url": value.RepositoryURL, "linkedin_url": value.LinkedInURL, "github_url": value.GitHubURL} {
		if field == "repository_url" && candidate == "" {
			return invalidField(field, "is required")
		}
		if candidate == "" {
			continue
		}
		if len(candidate) > 2048 {
			return invalidField(field, "is too long")
		}
		parsed, err := url.Parse(candidate)
		if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.User != nil || parsed.Fragment != "" {
			return invalidField(field, "must be an absolute HTTPS URL without credentials or a fragment")
		}
	}
	return nil
}

func alumniSlug(displayName string, graduationID GraduationID) string {
	var builder strings.Builder
	separator := false
	for _, character := range strings.ToLower(displayName) {
		if unicode.IsLetter(character) || unicode.IsDigit(character) {
			builder.WriteRune(character)
			separator = false
			continue
		}
		if builder.Len() > 0 && !separator {
			builder.WriteByte('-')
			separator = true
		}
	}
	base := strings.Trim(builder.String(), "-")
	if base == "" {
		base = "graduate"
	}
	id := strings.ReplaceAll(string(graduationID), "-", "")
	return base + "-" + id[len(id)-12:]
}
