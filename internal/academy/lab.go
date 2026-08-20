package academy

import "time"

const (
	MaximumLabRevisions   = 20
	maximumLabTitle       = 200
	maximumLabScenario    = 30000
	maximumLabArtifact    = 100000
	maximumLabFix         = 100000
	maximumLabFeedback    = 4000
	maximumWinnerCitation = 500
)

type BreakItLabStatus string

const (
	BreakItLabStatusDraft     BreakItLabStatus = "draft"
	BreakItLabStatusPublished BreakItLabStatus = "published"
	BreakItLabStatusArchived  BreakItLabStatus = "archived"
)

type BreakItLabPhase string

const (
	BreakItLabPhaseDraft     BreakItLabPhase = "draft"
	BreakItLabPhaseScheduled BreakItLabPhase = "scheduled"
	BreakItLabPhaseOpen      BreakItLabPhase = "open"
	BreakItLabPhaseClosed    BreakItLabPhase = "closed"
	BreakItLabPhaseArchived  BreakItLabPhase = "archived"
)

type BreakItLab struct {
	ID                BreakItLabID
	CourseID          CourseID
	Title             string
	Scenario          string
	BrokenArtifact    string
	OfficialSolution  string
	OpensAt           time.Time
	ClosesAt          time.Time
	Status            BreakItLabStatus
	CreatedByUserID   UserID
	PublishedByUserID *UserID
	PublishedAt       *time.Time
	ArchivedByUserID  *UserID
	ArchivedAt        *time.Time
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

type BreakItLabDraft struct {
	Title            string
	Scenario         string
	BrokenArtifact   string
	OfficialSolution string
	OpensAt          time.Time
	ClosesAt         time.Time
}

func NewBreakItLab(id BreakItLabID, courseID CourseID, draft BreakItLabDraft, actor UserID, at time.Time) (BreakItLab, error) {
	value := BreakItLab{ID: id, CourseID: courseID, Title: draft.Title, Scenario: draft.Scenario,
		BrokenArtifact: draft.BrokenArtifact, OfficialSolution: draft.OfficialSolution,
		OpensAt: draft.OpensAt.UTC(), ClosesAt: draft.ClosesAt.UTC(), Status: BreakItLabStatusDraft,
		CreatedByUserID: actor, CreatedAt: at.UTC(), UpdatedAt: at.UTC()}
	return value, value.Validate()
}

func (value BreakItLab) Validate() error {
	if err := validateBreakItLabID(value.ID); err != nil {
		return err
	}
	if err := validateCourseID(value.CourseID); err != nil {
		return err
	}
	if err := validateUserID("created_by_user_id", value.CreatedByUserID); err != nil {
		return err
	}
	if err := validateText("lab_title", value.Title, true, maximumLabTitle); err != nil {
		return err
	}
	if err := validateText("lab_scenario", value.Scenario, true, maximumLabScenario); err != nil {
		return err
	}
	if err := validateText("lab_broken_artifact", value.BrokenArtifact, true, maximumLabArtifact); err != nil {
		return err
	}
	if err := validateText("lab_official_solution", value.OfficialSolution, true, maximumLabArtifact); err != nil {
		return err
	}
	if value.OpensAt.IsZero() || value.ClosesAt.IsZero() || !value.ClosesAt.After(value.OpensAt) {
		return invalidField("lab_window", "must close after it opens")
	}
	if value.Status != BreakItLabStatusDraft && value.Status != BreakItLabStatusPublished && value.Status != BreakItLabStatusArchived {
		return invalidField("lab_status", "is invalid")
	}
	if err := validateTimeline(value.CreatedAt, value.UpdatedAt); err != nil {
		return err
	}
	if value.Status == BreakItLabStatusDraft && (value.PublishedAt != nil || value.PublishedByUserID != nil) {
		return invalidField("published_at", "must be absent for a draft")
	}
	if value.Status != BreakItLabStatusDraft {
		if value.PublishedAt == nil || value.PublishedByUserID == nil {
			return invalidField("published_at", "is required after publication")
		}
		if err := validateUserID("published_by_user_id", *value.PublishedByUserID); err != nil {
			return err
		}
		if value.PublishedAt.Before(value.CreatedAt) || value.PublishedAt.After(value.UpdatedAt) {
			return invalidField("published_at", "must be inside the lab timeline")
		}
	}
	if value.Status == BreakItLabStatusArchived {
		if value.ArchivedAt == nil || value.ArchivedByUserID == nil {
			return invalidField("archived_at", "is required after archival")
		}
		if err := validateUserID("archived_by_user_id", *value.ArchivedByUserID); err != nil {
			return err
		}
		if value.ArchivedAt.Before(value.CreatedAt) || value.ArchivedAt.After(value.UpdatedAt) || (value.PublishedAt != nil && value.ArchivedAt.Before(*value.PublishedAt)) {
			return invalidField("archived_at", "must follow publication inside the lab timeline")
		}
	} else if value.ArchivedAt != nil || value.ArchivedByUserID != nil {
		return invalidField("archived_at", "must be absent before archival")
	}
	return nil
}

func (value BreakItLab) Phase(at time.Time) BreakItLabPhase {
	if value.Status == BreakItLabStatusDraft {
		return BreakItLabPhaseDraft
	}
	if value.Status == BreakItLabStatusArchived {
		return BreakItLabPhaseArchived
	}
	at = at.UTC()
	if at.Before(value.OpensAt) {
		return BreakItLabPhaseScheduled
	}
	if at.Before(value.ClosesAt) {
		return BreakItLabPhaseOpen
	}
	return BreakItLabPhaseClosed
}

func (value BreakItLab) Update(draft BreakItLabDraft, expected, at time.Time) (BreakItLab, error) {
	if value.Status != BreakItLabStatusDraft || !value.UpdatedAt.Equal(expected.UTC()) || !at.UTC().After(value.UpdatedAt) {
		return BreakItLab{}, ErrLabConflict
	}
	value.Title, value.Scenario, value.BrokenArtifact, value.OfficialSolution = draft.Title, draft.Scenario, draft.BrokenArtifact, draft.OfficialSolution
	value.OpensAt, value.ClosesAt, value.UpdatedAt = draft.OpensAt.UTC(), draft.ClosesAt.UTC(), at.UTC()
	return value, value.Validate()
}

type LabSubmissionStatus string

const (
	LabSubmissionPending          LabSubmissionStatus = "pending"
	LabSubmissionChangesRequested LabSubmissionStatus = "changes_requested"
	LabSubmissionAccepted         LabSubmissionStatus = "accepted"
)

type LabSubmission struct {
	ID                LabSubmissionID
	LabID             BreakItLabID
	EnrollmentID      EnrollmentID
	CourseID          CourseID
	UserID            UserID
	CurrentRevisionID LabSubmissionRevisionID
	CurrentReviewID   *LabSubmissionReviewID
	Status            LabSubmissionStatus
	RevisionCount     int
	SubmittedAt       time.Time
	UpdatedAt         time.Time
	Revisions         []LabSubmissionRevision
	Reviews           []LabSubmissionReview
	Winner            *LabWinner
}

type LabSubmissionRevision struct {
	ID             LabSubmissionRevisionID
	SubmissionID   LabSubmissionID
	RevisionNumber int
	ProposedFix    string
	SubmittedAt    time.Time
}

func NewLabSubmissionRevision(id LabSubmissionRevisionID, submissionID LabSubmissionID, number int, fix string, at time.Time) (LabSubmissionRevision, error) {
	value := LabSubmissionRevision{ID: id, SubmissionID: submissionID, RevisionNumber: number, ProposedFix: fix, SubmittedAt: at.UTC()}
	if err := validateLabSubmissionRevisionID(value.ID); err != nil {
		return LabSubmissionRevision{}, err
	}
	if err := validateLabSubmissionID(value.SubmissionID); err != nil {
		return LabSubmissionRevision{}, err
	}
	if number < 1 || number > MaximumLabRevisions {
		return LabSubmissionRevision{}, invalidField("revision_number", "must be between 1 and 20")
	}
	if err := validateText("proposed_fix", fix, true, maximumLabFix); err != nil {
		return LabSubmissionRevision{}, err
	}
	if at.IsZero() {
		return LabSubmissionRevision{}, invalidField("submitted_at", "is required")
	}
	return value, nil
}

type LabReviewDecision string

const (
	LabReviewChangesRequested LabReviewDecision = "changes_requested"
	LabReviewAccepted         LabReviewDecision = "accepted"
)

type LabSubmissionReview struct {
	ID                 LabSubmissionReviewID
	SubmissionID       LabSubmissionID
	RevisionID         LabSubmissionRevisionID
	ReviewerUserID     UserID
	Decision           LabReviewDecision
	Feedback           string
	SupersedesReviewID *LabSubmissionReviewID
	ReviewedAt         time.Time
}

func NewLabSubmissionReview(id LabSubmissionReviewID, submission LabSubmission, revisionID LabSubmissionRevisionID, reviewer UserID, decision LabReviewDecision, feedback string, expected *LabSubmissionReviewID, at time.Time) (LabSubmissionReview, error) {
	if submission.CurrentRevisionID != revisionID || !sameLabReviewID(submission.CurrentReviewID, expected) {
		return LabSubmissionReview{}, ErrLabConflict
	}
	if decision != LabReviewChangesRequested && decision != LabReviewAccepted {
		return LabSubmissionReview{}, invalidField("review_decision", "must be changes_requested or accepted")
	}
	if err := validateText("review_feedback", feedback, true, maximumLabFeedback); err != nil {
		return LabSubmissionReview{}, err
	}
	value := LabSubmissionReview{ID: id, SubmissionID: submission.ID, RevisionID: revisionID, ReviewerUserID: reviewer, Decision: decision, Feedback: feedback, SupersedesReviewID: expected, ReviewedAt: at.UTC()}
	if err := validateLabSubmissionReviewID(id); err != nil {
		return LabSubmissionReview{}, err
	}
	if err := validateUserID("reviewer_user_id", reviewer); err != nil {
		return LabSubmissionReview{}, err
	}
	return value, nil
}

type LabWinner struct {
	ID               LabWinnerID
	LabID            BreakItLabID
	SubmissionID     LabSubmissionID
	ReviewID         LabSubmissionReviewID
	SelectedByUserID UserID
	Citation         string
	SelectedAt       time.Time
}

func NewLabWinner(id LabWinnerID, lab BreakItLab, submission LabSubmission, actor UserID, citation string, at time.Time) (LabWinner, error) {
	if lab.Phase(at) != BreakItLabPhaseClosed && lab.Phase(at) != BreakItLabPhaseArchived {
		return LabWinner{}, ErrLabConflict
	}
	if submission.LabID != lab.ID || submission.Status != LabSubmissionAccepted || submission.CurrentReviewID == nil || submission.Winner != nil {
		return LabWinner{}, ErrLabConflict
	}
	if err := validateText("winner_citation", citation, true, maximumWinnerCitation); err != nil {
		return LabWinner{}, err
	}
	value := LabWinner{ID: id, LabID: lab.ID, SubmissionID: submission.ID, ReviewID: *submission.CurrentReviewID, SelectedByUserID: actor, Citation: citation, SelectedAt: at.UTC()}
	if err := validateLabWinnerID(id); err != nil {
		return LabWinner{}, err
	}
	if err := validateUserID("selected_by_user_id", actor); err != nil {
		return LabWinner{}, err
	}
	return value, nil
}

func sameLabReviewID(left, right *LabSubmissionReviewID) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return *left == *right
}
