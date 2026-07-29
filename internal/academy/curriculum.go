package academy

import "time"

type CurriculumVersionStatus string

const (
	CurriculumVersionStatusDraft            CurriculumVersionStatus = "draft"
	CurriculumVersionStatusInReview         CurriculumVersionStatus = "in_review"
	CurriculumVersionStatusChangesRequested CurriculumVersionStatus = "changes_requested"
	CurriculumVersionStatusApproved         CurriculumVersionStatus = "approved"
)

func (status CurriculumVersionStatus) String() string {
	return string(status)
}

func (status CurriculumVersionStatus) valid() bool {
	switch status {
	case CurriculumVersionStatusDraft,
		CurriculumVersionStatusInReview,
		CurriculumVersionStatusChangesRequested,
		CurriculumVersionStatusApproved:
		return true
	default:
		return false
	}
}

type CurriculumVersion struct {
	ID              CurriculumVersionID
	CourseID        CourseID
	VersionNumber   int
	SourceVersionID *CurriculumVersionID
	CreatedByUserID UserID
	Status          CurriculumVersionStatus
	StatusChangedAt time.Time
	SubmittedAt     *time.Time
	LatestReviewID  *CurriculumReviewID
	ApprovedAt      *time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

func NewCurriculumVersion(
	id CurriculumVersionID,
	course Course,
	instructor CourseInstructorAssignment,
	versionNumber int,
	createdAt time.Time,
) (CurriculumVersion, error) {
	return newCurriculumVersion(id, course, instructor, versionNumber, nil, createdAt)
}

func CloneCurriculumVersion(
	id CurriculumVersionID,
	course Course,
	instructor CourseInstructorAssignment,
	versionNumber int,
	source CurriculumVersion,
	createdAt time.Time,
) (CurriculumVersion, error) {
	if err := source.Validate(); err != nil {
		return CurriculumVersion{}, err
	}
	if source.Status != CurriculumVersionStatusApproved {
		return CurriculumVersion{}, invalidField("source_curriculum_version_status", "must be approved")
	}
	if source.ID == id {
		return CurriculumVersion{}, invalidField("source_curriculum_version_id", "must differ from the new version")
	}
	if createdAt.Before(source.UpdatedAt) {
		return CurriculumVersion{}, invalidField("created_at", "must not precede the source version")
	}
	sourceID := source.ID
	return newCurriculumVersion(id, course, instructor, versionNumber, &sourceID, createdAt)
}

func newCurriculumVersion(
	id CurriculumVersionID,
	course Course,
	instructor CourseInstructorAssignment,
	versionNumber int,
	sourceVersionID *CurriculumVersionID,
	createdAt time.Time,
) (CurriculumVersion, error) {
	if err := course.Validate(); err != nil {
		return CurriculumVersion{}, err
	}
	if course.Status == CourseStatusArchived {
		return CurriculumVersion{}, invalidField("course_status", "archived courses cannot receive curriculum versions")
	}
	if err := instructor.Validate(); err != nil {
		return CurriculumVersion{}, err
	}
	if !instructor.CanManage(course.ID, instructor.InstructorUserID, createdAt) {
		return CurriculumVersion{}, invalidField("instructor_assignment", "must be active for the course")
	}

	version := CurriculumVersion{
		ID:              id,
		CourseID:        course.ID,
		VersionNumber:   versionNumber,
		SourceVersionID: sourceVersionID,
		CreatedByUserID: instructor.InstructorUserID,
		Status:          CurriculumVersionStatusDraft,
		StatusChangedAt: createdAt,
		CreatedAt:       createdAt,
		UpdatedAt:       createdAt,
	}
	if err := version.Validate(); err != nil {
		return CurriculumVersion{}, err
	}
	return version, nil
}

func (version CurriculumVersion) Validate() error {
	if err := validateCurriculumVersionID(version.ID); err != nil {
		return err
	}
	if err := validateCourseID(version.CourseID); err != nil {
		return err
	}
	if version.VersionNumber < 1 {
		return invalidField("version_number", "must be greater than zero")
	}
	if version.SourceVersionID != nil {
		if err := validateCurriculumVersionID(*version.SourceVersionID); err != nil {
			return invalidField("source_curriculum_version_id", "must be a canonical UUID")
		}
		if *version.SourceVersionID == version.ID {
			return invalidField("source_curriculum_version_id", "must differ from the version")
		}
	}
	if err := validateUserID("created_by_user_id", version.CreatedByUserID); err != nil {
		return err
	}
	if !version.Status.valid() {
		return invalidField("curriculum_version_status", "is unsupported")
	}
	if err := validateTimeline(version.CreatedAt, version.UpdatedAt); err != nil {
		return err
	}
	if err := validateWithinTimeline("status_changed_at", version.StatusChangedAt, version.CreatedAt, version.UpdatedAt); err != nil {
		return err
	}
	if err := validateOptionalWithinTimeline("submitted_at", version.SubmittedAt, version.CreatedAt, version.UpdatedAt); err != nil {
		return err
	}
	if version.LatestReviewID != nil {
		if err := validateCurriculumReviewID(*version.LatestReviewID); err != nil {
			return err
		}
	}
	if err := validateOptionalWithinTimeline("approved_at", version.ApprovedAt, version.CreatedAt, version.UpdatedAt); err != nil {
		return err
	}

	switch version.Status {
	case CurriculumVersionStatusDraft:
		if version.SubmittedAt != nil || version.LatestReviewID != nil || version.ApprovedAt != nil {
			return invalidField("curriculum_version_status", "conflicts with draft fields")
		}
	case CurriculumVersionStatusInReview:
		if version.SubmittedAt == nil || version.ApprovedAt != nil {
			return invalidField("curriculum_version_status", "conflicts with review fields")
		}
	case CurriculumVersionStatusChangesRequested:
		if version.SubmittedAt == nil || version.LatestReviewID == nil || version.ApprovedAt != nil {
			return invalidField("curriculum_version_status", "conflicts with change-request fields")
		}
	case CurriculumVersionStatusApproved:
		if version.SubmittedAt == nil || version.LatestReviewID == nil || version.ApprovedAt == nil {
			return invalidField("curriculum_version_status", "conflicts with approval fields")
		}
	}
	return nil
}

func (version *CurriculumVersion) Submit(instructor CourseInstructorAssignment, at time.Time) error {
	if version == nil {
		return invalidField("curriculum_version", "is required")
	}
	if err := version.Validate(); err != nil {
		return err
	}
	if err := instructor.Validate(); err != nil {
		return err
	}
	if !instructor.CanManage(version.CourseID, version.CreatedByUserID, at) {
		return invalidField("instructor_assignment", "must be active for the curriculum author and course")
	}
	if err := validateMutationTime(at, version.UpdatedAt); err != nil {
		return err
	}
	if version.Status != CurriculumVersionStatusDraft && version.Status != CurriculumVersionStatusChangesRequested {
		return invalidTransition("curriculum version", version.Status, CurriculumVersionStatusInReview)
	}

	candidate := *version
	candidate.Status = CurriculumVersionStatusInReview
	candidate.StatusChangedAt = at
	candidate.SubmittedAt = &at
	candidate.UpdatedAt = at
	if err := candidate.Validate(); err != nil {
		return err
	}
	*version = candidate
	return nil
}

type CurriculumReviewDecision string

const (
	CurriculumReviewDecisionChangesRequested CurriculumReviewDecision = "changes_requested"
	CurriculumReviewDecisionApproved         CurriculumReviewDecision = "approved"
)

func (decision CurriculumReviewDecision) valid() bool {
	return decision == CurriculumReviewDecisionChangesRequested || decision == CurriculumReviewDecisionApproved
}

type CurriculumReview struct {
	ID                  CurriculumReviewID
	CurriculumVersionID CurriculumVersionID
	Decision            CurriculumReviewDecision
	ReviewerUserID      UserID
	Feedback            string
	DecidedAt           time.Time
}

func (review CurriculumReview) Validate() error {
	if err := validateCurriculumReviewID(review.ID); err != nil {
		return err
	}
	if err := validateCurriculumVersionID(review.CurriculumVersionID); err != nil {
		return err
	}
	if !review.Decision.valid() {
		return invalidField("curriculum_review_decision", "is unsupported")
	}
	if err := validateUserID("reviewer_user_id", review.ReviewerUserID); err != nil {
		return err
	}
	if review.DecidedAt.IsZero() {
		return invalidField("decided_at", "is required")
	}
	if review.Decision == CurriculumReviewDecisionChangesRequested {
		return validateReason("review_feedback", review.Feedback)
	}
	return validateText("review_feedback", review.Feedback, false, maxReasonLength)
}

func (version *CurriculumVersion) RequestChanges(
	reviewID CurriculumReviewID,
	reviewer UserID,
	feedback string,
	at time.Time,
) (CurriculumReview, error) {
	return version.review(reviewID, CurriculumReviewDecisionChangesRequested, reviewer, feedback, at)
}

func (version *CurriculumVersion) Approve(
	reviewID CurriculumReviewID,
	reviewer UserID,
	at time.Time,
) (CurriculumReview, error) {
	return version.review(reviewID, CurriculumReviewDecisionApproved, reviewer, "", at)
}

func (version *CurriculumVersion) review(
	reviewID CurriculumReviewID,
	decision CurriculumReviewDecision,
	reviewer UserID,
	feedback string,
	at time.Time,
) (CurriculumReview, error) {
	if version == nil {
		return CurriculumReview{}, invalidField("curriculum_version", "is required")
	}
	if err := version.Validate(); err != nil {
		return CurriculumReview{}, err
	}
	if version.Status != CurriculumVersionStatusInReview {
		target := CurriculumVersionStatusChangesRequested
		if decision == CurriculumReviewDecisionApproved {
			target = CurriculumVersionStatusApproved
		}
		return CurriculumReview{}, invalidTransition("curriculum version", version.Status, target)
	}
	if reviewer == version.CreatedByUserID {
		return CurriculumReview{}, invalidField("reviewer_user_id", "must differ from the curriculum author")
	}
	if err := validateMutationTime(at, version.UpdatedAt); err != nil {
		return CurriculumReview{}, err
	}
	review := CurriculumReview{
		ID:                  reviewID,
		CurriculumVersionID: version.ID,
		Decision:            decision,
		ReviewerUserID:      reviewer,
		Feedback:            feedback,
		DecidedAt:           at,
	}
	if err := review.Validate(); err != nil {
		return CurriculumReview{}, err
	}

	candidate := *version
	candidate.LatestReviewID = &review.ID
	candidate.StatusChangedAt = at
	candidate.UpdatedAt = at
	if decision == CurriculumReviewDecisionChangesRequested {
		candidate.Status = CurriculumVersionStatusChangesRequested
	} else {
		candidate.Status = CurriculumVersionStatusApproved
		candidate.ApprovedAt = &at
	}
	if err := candidate.Validate(); err != nil {
		return CurriculumReview{}, err
	}
	*version = candidate
	return review, nil
}
